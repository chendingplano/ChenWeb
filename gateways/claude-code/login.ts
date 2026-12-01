import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";

// Claude Code subscription sign-in (openspec assistant-accounts). `claude auth login` prints an
// address, the user signs in there and gets a code, and the code is typed back to the same process.
// Claude Code saves the sign-in in the config folder (CLAUDE_CONFIG_DIR) it was started with, so
// SemOS never sees the tokens.

export interface LoginStart { verificationUrl: string; userCode: string; needsCode: true }
export interface LoginState { signedIn: boolean; pending: boolean; email?: string; plan?: string }

const START_WAIT_MS = 20_000;
const FINISH_WAIT_MS = 45_000;
const STATUS_WAIT_MS = 15_000;
// Terminal escape sequences, including the links Claude Code wraps its address in.
const ESCAPES = /\u001b\][^\u0007\u001b]*(?:\u0007|\u001b\\)|\u001b\[[0-9;?]*[ -/]*[@-~]/g;

/** The sign-in address in what the process printed so far. */
export function findAddress(output: string): string | undefined {
  return output.replace(ESCAPES, "").match(/https:\/\/\S+/)?.[0];
}

export class ClaudeLoginManager {
  #pending = new Map<string, ChildProcessWithoutNullStreams>();
  /** executable: the claude program; baseEnv: the environment without any account variables. */
  constructor(private readonly executable: string, private readonly baseEnv: () => Record<string, string | undefined>) {}

  #env(home: string) { return { ...this.baseEnv(), CLAUDE_CONFIG_DIR: home, BROWSER: "true" } as Record<string, string>; }

  /** Starts the sign-in in the account's config folder and returns the address to open. */
  async start(home: string): Promise<LoginStart> {
    this.#stop(home);
    const child = spawn(this.executable, ["auth", "login", "--claudeai"], { env: this.#env(home), stdio: ["pipe", "pipe", "pipe"] });
    this.#pending.set(home, child);
    child.on("exit", () => { if (this.#pending.get(home) === child) this.#pending.delete(home); });
    let output = "";
    const address = await new Promise<string | undefined>((resolve) => {
      const timer = setTimeout(() => resolve(undefined), START_WAIT_MS);
      const seen = (chunk: Buffer) => { output += chunk.toString(); const url = findAddress(output); if (url) { clearTimeout(timer); resolve(url); } };
      child.stdout.on("data", seen); child.stderr.on("data", seen);
      child.on("exit", () => { clearTimeout(timer); resolve(undefined); });
      child.on("error", () => { clearTimeout(timer); resolve(undefined); });
    });
    if (!address) { this.#stop(home); throw new Error("Claude Code did not print a sign-in address"); }
    return { verificationUrl: address, userCode: "", needsCode: true };
  }

  /** Types the code the user got into the waiting sign-in and waits for it to finish. True when it signed in. */
  async submit(home: string, code: string): Promise<boolean> {
    const child = this.#pending.get(home);
    if (!child) throw new Error("no sign-in is waiting; start again");
    const ended = new Promise<number | null>((resolve) => {
      const timer = setTimeout(() => resolve(null), FINISH_WAIT_MS);
      child.on("exit", (status) => { clearTimeout(timer); resolve(status); });
    });
    child.stdin.write(`${code.trim()}\n`);
    const status = await ended;
    if (status === null) this.#stop(home);
    return status === 0;
  }

  #stop(home: string) {
    const child = this.#pending.get(home);
    this.#pending.delete(home);
    if (child && child.exitCode === null) child.kill();
  }

  /** Signed in with a Claude subscription (not a key from the environment) in this config folder. */
  async state(home: string): Promise<LoginState> {
    const pending = this.#pending.has(home);
    const out = await new Promise<string>((resolve) => {
      const child = spawn(this.executable, ["auth", "status", "--json"], { env: this.#env(home), stdio: ["ignore", "pipe", "ignore"] });
      let text = "";
      const timer = setTimeout(() => child.kill(), STATUS_WAIT_MS);
      child.stdout.on("data", (chunk) => { text += chunk.toString(); });
      child.on("exit", () => { clearTimeout(timer); resolve(text); });
      child.on("error", () => { clearTimeout(timer); resolve(""); });
    });
    try {
      const status = JSON.parse(out) as { loggedIn?: boolean; authMethod?: string; email?: string; subscriptionType?: string };
      const signedIn = status.loggedIn === true && status.authMethod === "claude.ai";
      return { signedIn, pending, ...(signedIn && status.email ? { email: status.email } : {}), ...(signedIn && status.subscriptionType ? { plan: status.subscriptionType } : {}) };
    } catch { return { signedIn: false, pending }; }
  }
}

/** The claude program the SDK ships for this machine (CLAUDE_CODE_EXECUTABLE overrides it); else the one on the path. */
export function claudeExecutable(): string {
  if (process.env.CLAUDE_CODE_EXECUTABLE) return process.env.CLAUDE_CODE_EXECUTABLE;
  try { return Bun.resolveSync(`@anthropic-ai/claude-agent-sdk-${process.platform}-${process.arch}/claude`, import.meta.dir); } catch { return "claude"; }
}
