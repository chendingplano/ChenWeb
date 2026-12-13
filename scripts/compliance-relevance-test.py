#!/usr/bin/env python3
"""Test a compliance relevance prompt against reference answers.

The test reuses relevance requests that real review runs logged (public.llm_usage_event plus the
request and response bodies under the LLM log folder). Each request holds one activity and its
candidates. A stronger model answers yes or no for every candidate; those are the reference answers.
A prompt under test is then sent the same inputs, and the report shows, for every score cut-off,
how many of the reference "yes" candidates it keeps and how many candidates it passes on.

Run from ChenWeb with the database settings loaded (PG_HOST, PG_PORT, PG_USER_NAME or PG_USER,
PG_PASSWORD, PG_DB_NAME):

  mise exec -- python3 scripts/compliance-relevance-test.py sample --out DIR --log-root ~/Apps/llm-logs \
      --prompt-name prompt-review-compliance-relevance-v5.md --per-kind 10
  mise exec -- python3 scripts/compliance-relevance-test.py reference --out DIR --model <strong model> \
      --prompt prompts/prompt-review-compliance-relevance-reference-v1.md
  mise exec -- python3 scripts/compliance-relevance-test.py run --out DIR --label v6 --repeat 2 \
      --prompt prompts/prompt-review-compliance-relevance-v6.md
  python3 scripts/compliance-relevance-test.py report --out DIR

The logged answers of the sampled requests are reported as the run "logged". The API key is read
from public.llm_account for the account that made the logged request; it is never printed.
Every step can be re-run: requests that already have an answer in DIR are skipped.
"""

import argparse
import concurrent.futures
import gzip
import json
import os
import random
import subprocess
import sys
import threading
import urllib.request

CUTOFFS = range(0, 10)


def fail(msg):
    print(msg, file=sys.stderr)
    sys.exit(1)


def psql_json(sql):
    """Run a query whose single column is JSON; return the parsed rows."""
    env = dict(os.environ)
    if "PG_PASSWORD" in env:
        env["PGPASSWORD"] = env["PG_PASSWORD"]
    user = env.get("PG_USER_NAME") or env.get("PG_USER") or ""
    db = env.get("PG_DB_NAME") or ""
    if not db or not user:
        fail("Set PG_DB_NAME and PG_USER_NAME (or PG_USER), for example with mise exec (MID-20261213-53)")
    cmd = ["psql", "-X", "-At", "-v", "ON_ERROR_STOP=1", "-h", env.get("PG_HOST", "/tmp"),
           "-p", env.get("PG_PORT", "5432"), "-U", user, "-d", db, "-c", sql]
    out = subprocess.run(cmd, env=env, capture_output=True, text=True)
    if out.returncode != 0:
        fail(f"Database query failed: {out.stderr.strip()} (MID-20261213-58)")
    return [json.loads(line) for line in out.stdout.splitlines() if line.strip()]


def sql_text(s):
    return "'" + s.replace("'", "''") + "'"


def read_jsonl(path):
    if not os.path.exists(path):
        return []
    with open(path, encoding="utf-8") as f:
        return [json.loads(line) for line in f if line.strip()]


_write_lock = threading.Lock()


def append_jsonl(path, row):
    with _write_lock, open(path, "a", encoding="utf-8") as f:
        f.write(json.dumps(row, ensure_ascii=False) + "\n")


def read_prompt(path):
    with open(path, encoding="utf-8") as f:
        return f.read()


# ---------------------------------------------------------------- sample

def cmd_sample(args):
    os.makedirs(args.out, exist_ok=True)
    path = os.path.join(args.out, "cases.jsonl")
    if os.path.exists(path):
        fail(f"{path} already exists; use a new --out folder for a new sample (MID-20261213-92)")
    rows = psql_json(f"""SELECT row_to_json(e) FROM (
        SELECT id, account_id, record_id, input_body_ref, output_body_ref FROM public.llm_usage_event
        WHERE prompt_name = {sql_text(args.prompt_name)} AND error_message = ''
          AND input_body_ref <> '' AND output_body_ref <> ''
        ORDER BY request_started_at) e""")
    by_kind, seen, unreadable = {}, set(), 0
    for r in rows:
        try:
            req = json.load(gzip.open(os.path.join(args.log_root, r["input_body_ref"])))
            resp = json.load(gzip.open(os.path.join(args.log_root, r["output_body_ref"])))
        except (OSError, ValueError):
            unreadable += 1
            continue
        msgs = req.get("messages") or []
        # Only first tries: a correction request carries the earlier answer and more messages.
        if len(msgs) != 2 or msgs[0].get("role") != "system" or msgs[1].get("role") != "user":
            continue
        try:
            user = json.loads(msgs[1]["content"])
            answer = json.loads(resp["choices"][0]["message"]["content"])
        except (ValueError, KeyError, IndexError, TypeError):
            continue
        activity = user.get("activity") or {}
        cands = user.get("candidates") or []
        scores = parse_scores(answer, [c["key"] for c in cands])
        if not cands or scores is None:
            continue
        identity = (r["record_id"], activity.get("kind"), activity.get("label"), activity.get("line_start"))
        if identity in seen:
            continue
        seen.add(identity)
        by_kind.setdefault(activity.get("kind") or "", []).append({
            "case_id": r["id"], "account_id": r["account_id"], "record_id": r["record_id"],
            "kind": activity.get("kind"), "label": activity.get("label"), "model": req.get("model"),
            "user_message": msgs[1]["content"],
            "candidate_types": {c["key"]: c.get("type") for c in cands},
            "logged_scores": scores,
        })
    rng = random.Random(args.seed)
    picked = []
    for kind in sorted(by_kind):
        group = by_kind[kind]
        rng.shuffle(group)
        picked += group[:args.per_kind]
        print(f"kind {kind}: {len(group)} activities found, {min(len(group), args.per_kind)} taken")
    for case in picked:
        append_jsonl(path, case)
    pairs = sum(len(c["candidate_types"]) for c in picked)
    print(f"Wrote {len(picked)} activities, {pairs} candidates to {path}; "
          f"{unreadable} logged requests had no readable body files (MID-20261213-42)")


def parse_scores(answer, keys):
    """Scores from an answer: {"c1": 3} or {"c1": {"score": 3, ...}}. None if any key is wrong."""
    if not isinstance(answer, dict):
        return None
    scores = {}
    for k in keys:
        v = answer.get(k)
        if isinstance(v, dict):
            v = v.get("score")
        if isinstance(v, bool) or not isinstance(v, (int, float)) or v != int(v) or not 0 <= v <= 9:
            return None
        scores[k] = int(v)
    return scores


# ---------------------------------------------------------------- model calls

_accounts = {}


def account(account_id):
    if account_id not in _accounts:
        rows = psql_json(f"""SELECT row_to_json(a) FROM (SELECT base_url, api_key_ref FROM public.llm_account
            WHERE id = {sql_text(account_id)}) a""")
        if not rows:
            fail(f"LLM account {account_id} not found in public.llm_account (MID-20261213-70)")
        _accounts[account_id] = rows[0]
    return _accounts[account_id]


def chat(account_id, body, timeout):
    acc = account(account_id)
    req = urllib.request.Request(acc["base_url"].rstrip("/") + "/chat/completions",
                                 data=json.dumps(body).encode("utf-8"),
                                 headers={"Content-Type": "application/json",
                                          "Authorization": "Bearer " + acc["api_key_ref"]})
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        data = json.load(resp)
    return data["choices"][0]["message"]["content"], data.get("usage") or {}


def run_cases(cases, workers, work):
    errors = []
    with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as pool:
        futures = {pool.submit(work, c): c for c in cases}
        for i, fut in enumerate(concurrent.futures.as_completed(futures), 1):
            try:
                fut.result()
            except Exception as exc:  # one failed activity must not stop the others
                errors.append(f"{futures[fut]['case_id']}: {exc}")
            print(f"\r{i}/{len(cases)} done, {len(errors)} failed", end="", file=sys.stderr)
    print(file=sys.stderr)
    for e in errors:
        print(f"Failed: {e} (MID-20261213-98)", file=sys.stderr)


def load_cases(out):
    cases = read_jsonl(os.path.join(out, "cases.jsonl"))
    if not cases:
        fail(f"No cases in {out}; run the sample step first (MID-20261213-04)")
    return cases


# ---------------------------------------------------------------- reference

def cmd_reference(args):
    cases = load_cases(args.out)
    path = os.path.join(args.out, "reference.jsonl")
    done = {r["case_id"] for r in read_jsonl(path)}
    system = read_prompt(args.prompt)

    def work(case):
        keys = list(case["candidate_types"])
        for _ in range(args.tries):
            body = {"model": args.model, "thinking": {"type": "enabled"},
                    "response_format": {"type": "json_object"},
                    "messages": [{"role": "system", "content": system},
                                 {"role": "user", "content": case["user_message"]}]}
            content, usage = chat(case["account_id"], body, args.timeout)
            try:
                answer = json.loads(content)
            except ValueError:
                continue
            if all(answer.get(k) in ("yes", "no") for k in keys):
                append_jsonl(path, {"case_id": case["case_id"], "model": args.model,
                                    "answers": {k: answer[k] for k in keys}, "usage": usage})
                return
        raise RuntimeError(f"no valid answer after {args.tries} tries")

    run_cases([c for c in cases if c["case_id"] not in done], args.workers, work)


# ---------------------------------------------------------------- run

def cmd_run(args):
    if args.label == "logged":
        fail('The label "logged" is kept for the logged answers; choose another (MID-20261213-41)')
    cases = load_cases(args.out)
    path = os.path.join(args.out, f"run-{args.label}.jsonl")
    done = {(r["case_id"], r["repeat"]) for r in read_jsonl(path)}
    system = read_prompt(args.prompt)
    jobs = [dict(c, repeat=n) for c in cases for n in range(1, args.repeat + 1)
            if (c["case_id"], n) not in done]

    def work(job):
        keys = list(job["candidate_types"])
        model = args.model or job["model"]
        invalid = 0
        for _ in range(args.tries):
            body = {"model": model, "temperature": 0, "thinking": {"type": "disabled"},
                    "response_format": {"type": "json_object"},
                    "messages": [{"role": "system", "content": system},
                                 {"role": "user", "content": job["user_message"]}]}
            content, usage = chat(job["account_id"], body, args.timeout)
            try:
                scores = parse_scores(json.loads(content), keys)
            except ValueError:
                scores = None
            if scores is not None:
                append_jsonl(path, {"case_id": job["case_id"], "repeat": job["repeat"], "model": model,
                                    "scores": scores, "invalid_tries": invalid,
                                    "output_tokens": usage.get("completion_tokens")})
                return
            invalid += 1
        raise RuntimeError(f"no valid answer after {args.tries} tries")

    run_cases(jobs, args.workers, work)


# ---------------------------------------------------------------- report

def cmd_report(args):
    cases = {c["case_id"]: c for c in load_cases(args.out)}
    ref = {r["case_id"]: r["answers"] for r in read_jsonl(os.path.join(args.out, "reference.jsonl"))}
    if not ref:
        fail("No reference answers yet; run the reference step first (MID-20261213-80)")
    runs = {"logged": {(cid, 1): {"scores": c["logged_scores"], "output_tokens": None}
                       for cid, c in cases.items()}}
    for name in sorted(os.listdir(args.out)):
        if name.startswith("run-") and name.endswith(".jsonl"):
            runs[name[4:-6]] = {(r["case_id"], r["repeat"]): r for r in read_jsonl(os.path.join(args.out, name))}

    ids = [cid for cid in cases if cid in ref]
    pairs = [(cid, k) for cid in ids for k in cases[cid]["candidate_types"]]
    yes = {p for p in pairs if ref[p[0]][p[1]] == "yes"}
    lines = [f"# Relevance test: {len(ids)} activities, {len(pairs)} candidates, "
             f"{len(yes)} relevant by the reference answers", ""]

    for label, run in runs.items():
        repeats = sorted({rep for (_, rep) in run})
        lines += [f"## {label}", ""]
        for rep in repeats:
            got = {(cid, k): s for (cid, r), row in run.items() if r == rep and cid in ref
                   for k, s in row["scores"].items()}
            missing = sum(1 for p in pairs if p not in got)
            toks = [row["output_tokens"] for (cid, r), row in run.items() if r == rep and row.get("output_tokens")]
            head = f"Repeat {rep}" + (f", average output tokens {sum(toks) / len(toks):.0f}" if toks else "")
            lines += [head + (f", {missing} candidates without an answer" if missing else ""), "",
                      "| Keep score ≥ | Relevant kept | Candidates passed on | Of those, not relevant |",
                      "|---|---|---|---|"]
            for cut in CUTOFFS:
                kept = {p for p in pairs if got.get(p, -1) >= cut}
                lines.append(f"| {cut} | {len(kept & yes)} of {len(yes)} ({pct(len(kept & yes), len(yes))}) "
                             f"| {len(kept)} | {len(kept - yes)} |")
            lines += ["", "Scores given (relevant by reference / not relevant):", ""]
            hist = [f"{s}: {sum(1 for p in yes if got.get(p) == s)} / "
                    f"{sum(1 for p in pairs if p not in yes and got.get(p) == s)}" for s in CUTOFFS]
            lines += ["  " + ", ".join(hist), ""]
            lines += ["Relevant kept by candidate type, at keep score ≥ 2 / ≥ 3 / ≥ 4:", ""]
            for t in sorted({cases[c]["candidate_types"][k] for c, k in pairs}):
                ty = {p for p in yes if cases[p[0]]["candidate_types"][p[1]] == t}
                cells = [f"{sum(1 for p in ty if got.get(p, -1) >= c)}" for c in (2, 3, 4)]
                lines.append(f"  {t}: {' / '.join(cells)} of {len(ty)}")
            lines.append("")
        if len(repeats) > 1:
            a = {(cid, k): s for (cid, r), row in run.items() if r == repeats[0] for k, s in row["scores"].items()}
            b = {(cid, k): s for (cid, r), row in run.items() if r == repeats[1] for k, s in row["scores"].items()}
            both = [p for p in pairs if p in a and p in b]
            for cut in (2, 3, 4):
                same = sum(1 for p in both if (a[p] >= cut) == (b[p] >= cut))
                lines.append(f"Repeats 1 and 2 make the same keep decision at score ≥ {cut}: "
                             f"{same} of {len(both)} ({pct(same, len(both))})")
            lines.append("")
    text = "\n".join(lines)
    with open(os.path.join(args.out, "report.md"), "w", encoding="utf-8") as f:
        f.write(text + "\n")
    print(text)


def pct(n, d):
    return f"{100 * n / d:.0f}%" if d else "-"


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = p.add_subparsers(dest="cmd", required=True)
    s = sub.add_parser("sample", help="pick logged relevance requests as test cases")
    s.add_argument("--out", required=True)
    s.add_argument("--log-root", required=True, help="folder the logged body references resolve under")
    s.add_argument("--prompt-name", required=True, help="prompt_name of the logged requests")
    s.add_argument("--per-kind", type=int, default=10, help="activities per activity kind")
    s.add_argument("--seed", type=int, default=1)
    for name, helptext in (("reference", "get reference yes/no answers from a strong model"),
                           ("run", "send the cases with a prompt under test")):
        r = sub.add_parser(name, help=helptext)
        r.add_argument("--out", required=True)
        r.add_argument("--prompt", required=True, help="system prompt file")
        r.add_argument("--workers", type=int, default=8)
        r.add_argument("--tries", type=int, default=3)
        r.add_argument("--timeout", type=int, default=600)
    sub.choices["reference"].add_argument("--model", required=True, help="model name sent to the provider")
    sub.choices["run"].add_argument("--model", help="model name; default: the model of the logged request")
    sub.choices["run"].add_argument("--label", required=True)
    sub.choices["run"].add_argument("--repeat", type=int, default=1)
    rp = sub.add_parser("report", help="compare the runs with the reference answers")
    rp.add_argument("--out", required=True)
    args = p.parse_args()
    {"sample": cmd_sample, "reference": cmd_reference, "run": cmd_run, "report": cmd_report}[args.cmd](args)


if __name__ == "__main__":
    main()
