import { randomBytes } from "node:crypto";
import { closeSync, constants, fstatSync, lstatSync, mkdirSync, mkdtempSync, openSync, readSync, readdirSync, realpathSync, rmSync, writeFileSync, type Stats } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const filename = "marker.txt";

function sameEntry(a: Stats, b: Stats) {
  return a.dev === b.dev && a.ino === b.ino;
}

export function createCodexWorkspace() {
  const root = mkdtempSync(join(realpathSync(tmpdir()), "gateway-codex-"));
  const originalRoot = lstatSync(root);
  const home = join(root, "home");
  const work = join(root, "work");
  const file = join(work, filename);
  const marker = randomBytes(16).toString("hex") + "\n";
  const edited = marker + "gateway-codex-edit\n";
  let closed = false;
  const close = () => {
    if (closed) return;
    if (!sameEntry(lstatSync(root), originalRoot)) throw new Error("workspace-replaced");
    rmSync(root, { recursive: true });
    closed = true;
  };

  try {
    mkdirSync(home, { mode: 0o700 });
    mkdirSync(work, { mode: 0o700 });
    writeFileSync(file, marker, { flag: "wx", mode: 0o600 });
    const originalHome = lstatSync(home);
    const originalWork = lstatSync(work);
    const originalFile = lstatSync(file);
    let beforeEdit: { turnID: string; initial: boolean } | undefined;

    function privateDirectory(path: string, original: Stats) {
      const info = lstatSync(path);
      return info.isDirectory() && sameEntry(info, original) && (info.mode & 0o777) === 0o700;
    }

    function matches(state: "initial" | "edited") {
      const want = Buffer.from(state === "initial" ? marker : edited);
      try {
        if (closed || !privateDirectory(root, originalRoot) || readdirSync(root).sort().join("\0") !== "home\0work" ||
            !privateDirectory(home, originalHome) || readdirSync(home).length !== 0 ||
            !privateDirectory(work, originalWork) || readdirSync(work).join("\0") !== filename) return false;
        const fd = openSync(file, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
        try {
          const info = fstatSync(fd);
          if (!info.isFile() || !sameEntry(info, originalFile) || info.nlink !== 1 || info.size !== want.length ||
              (info.mode & 0o777) !== 0o600) return false;
          const bytes = Buffer.alloc(want.length + 1);
          const n = readSync(fd, bytes, 0, bytes.length, 0);
          return n === want.length && bytes.subarray(0, n).equals(want);
        } finally {
          closeSync(fd);
        }
      } catch {
        return false;
      }
    }

    function checkBeforeEdit(turnID: string) {
      beforeEdit ??= { turnID, initial: matches("initial") };
      return unchangedBeforeEdit(turnID);
    }

    function unchangedBeforeEdit(turnID: string) {
      return beforeEdit?.turnID === turnID && beforeEdit.initial;
    }

    return { home, work, file, marker, edited, matches, checkBeforeEdit, unchangedBeforeEdit, close };
  } catch {
    close();
    throw new Error("workspace-setup-failed");
  }
}

export type CodexWorkspace = ReturnType<typeof createCodexWorkspace>;
