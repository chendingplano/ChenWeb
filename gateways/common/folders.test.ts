import { describe, expect, test } from "bun:test";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { FolderError, PerFolder, checkFolder, requestedFolder, routeByFolder } from "./folders.ts";

describe("session folders", () => {
  test("a folder must be an absolute existing directory", () => {
    const dir = mkdtempSync(join(tmpdir(), "folders-"));
    expect(checkFolder(dir + "/")).toBe(dir);
    expect(() => checkFolder("relative/path")).toThrow(FolderError);
    expect(() => checkFolder(join(dir, "missing"))).toThrow(FolderError);
  });

  test("the folder comes from the query, or from a turn's body", async () => {
    expect(await requestedFolder(new Request("http://g/v1/sessions?cwd=%2Fa"))).toBe("/a");
    expect(await requestedFolder(new Request("http://g/v1/turns", { method: "POST", body: JSON.stringify({ message: "hi", cwd: "/b" }) }))).toBe("/b");
    expect(await requestedFolder(new Request("http://g/v1/sessions"))).toBeUndefined();
  });

  test("one value per folder, made once", () => {
    let made = 0;
    const map = new PerFolder((folder) => ({ folder, n: ++made }));
    expect(map.get("/a")).toBe(map.get("/a"));
    map.get("/b");
    expect(made).toBe(2);
  });

  test("routing checks the secret before the folder, and reads the body only from a clone", async () => {
    const dir = mkdtempSync(join(tmpdir(), "folders-"));
    const seen: string[] = [];
    const route = routeByFolder("s", "/default", (folder) => async (request) => { seen.push(`${folder}:${await request.text()}`); return new Response("ok"); });
    expect((await route(new Request("http://g/v1/sessions?cwd=relative"))).status).toBe(401);
    const bad = await route(new Request("http://g/v1/sessions?cwd=relative", { headers: { authorization: "Bearer s" } }));
    expect(bad.status).toBe(400);
    await route(new Request("http://g/v1/turns", { method: "POST", headers: { authorization: "Bearer s" }, body: JSON.stringify({ message: "hi", cwd: dir }) }));
    await route(new Request("http://g/v1/sessions", { headers: { authorization: "Bearer s" } }));
    expect(seen).toEqual([`${dir}:${JSON.stringify({ message: "hi", cwd: dir })}`, "/default:"]);
  });
});
