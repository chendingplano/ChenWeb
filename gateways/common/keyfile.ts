import { chmodSync, existsSync, mkdirSync, readFileSync, renameSync, statSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";

// Provider keys live in one owner-only file outside the repository, one
// `NAME=value` per line. Keys are write-only: callers can ask whether one is
// set and since when, never read it back through a route. Only a gateway
// building a session's environment calls get().

export class KeyFileError extends Error {}

const NAME = /^[A-Z0-9_]{1,120}$/;
const MAX_KEY = 4096;

/** The variable name for a provider plan's key, for example PROVIDER_DEEPSEEK_PAYG_KEY. */
export function keyName(providerId: string, planId: string): string {
  const part = (value: string) => value.toUpperCase().replace(/[^A-Z0-9]+/g, "_");
  return `PROVIDER_${part(providerId)}_${part(planId)}_KEY`;
}

export class KeyFile {
  #values = new Map<string, string>();
  #setAt = new Map<string, string>();

  constructor(readonly path: string) { this.#load(); }

  #load() {
    this.#values.clear();
    this.#setAt.clear();
    if (!existsSync(this.path)) return;
    const mode = statSync(this.path).mode & 0o777;
    if (mode & 0o077) throw new KeyFileError(`Key file ${this.path} is readable by other users (mode ${mode.toString(8)}). Run: chmod 600 ${this.path}`);
    for (const line of readFileSync(this.path, "utf8").split("\n")) {
      const since = line.match(/^# set ([A-Z0-9_]+) (\S+)$/);
      if (since) { this.#setAt.set(since[1]!, since[2]!); continue; }
      const eq = line.indexOf("=");
      if (eq < 1 || line.startsWith("#")) continue;
      const name = line.slice(0, eq).trim();
      const value = line.slice(eq + 1).trim();
      if (NAME.test(name) && value) this.#values.set(name, value);
    }
  }

  has(name: string): boolean { this.#load(); return this.#values.has(name); }
  /** When the key was last set, or undefined for a key set by hand. */
  setAt(name: string): string | undefined { this.#load(); return this.#values.has(name) ? this.#setAt.get(name) : undefined; }
  /** The key itself: for building a session's environment only. */
  get(name: string): string | undefined { this.#load(); return this.#values.get(name); }

  /** Removes all currently configured key values without exposing their list. */
  redact(text: string): string {
    this.#load();
    for (const value of this.#values.values()) text = text.split(value).join("[key]");
    return text;
  }

  set(name: string, value: string, now = new Date()): void {
    if (!NAME.test(name)) throw new KeyFileError("invalid key name");
    if (!value || value.length > MAX_KEY || /[\u0000-\u001f\u007f\s]/.test(value)) throw new KeyFileError("a key must be one line of visible characters, at most 4096 long");
    this.#load();
    this.#values.set(name, value);
    this.#setAt.set(name, now.toISOString());
    this.#save();
  }

  remove(name: string): boolean {
    this.#load();
    const had = this.#values.delete(name);
    this.#setAt.delete(name);
    if (had) this.#save();
    return had;
  }

  // Atomic: written to a sibling file with owner-only mode, then renamed.
  #save() {
    mkdirSync(dirname(this.path), { recursive: true, mode: 0o700 });
    const lines = [...this.#values].flatMap(([name, value]) => [this.#setAt.has(name) ? `# set ${name} ${this.#setAt.get(name)}` : "", `${name}=${value}`]).filter(Boolean);
    const temp = join(dirname(this.path), `.${Math.random().toString(36).slice(2)}.tmp`);
    writeFileSync(temp, `${lines.join("\n")}\n`, { mode: 0o600 });
    chmodSync(temp, 0o600);
    renameSync(temp, this.path);
  }
}
