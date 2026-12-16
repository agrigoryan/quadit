// Windows PowerShell, which every Windows has, as the app asks the system
// what Node cannot (the registry: windows-environment.ts; the person's full
// name: account-name.ts). The script is handed over encoded on the command
// line, and what it gives back travels as base64 of UTF-8, so neither the
// console's code page nor anything in it can change a word.

import { win32 } from "node:path";

/**
 * The program and arguments that run `script`: Windows PowerShell by its
 * place in the system folder, without the person's profile.
 */
export function powershell(script: string): { program: string; args: string[] } {
  return {
    program: win32.join(
      process.env.SystemRoot ?? "C:\\Windows",
      "System32",
      "WindowsPowerShell",
      "v1.0",
      "powershell.exe",
    ),
    args: ["-NoProfile", "-NonInteractive", "-EncodedCommand", Buffer.from(script, "utf16le").toString("base64")],
  };
}

/** A PowerShell statement that writes the string `expression` gives out, as base64 of its UTF-8, for textOut. */
export function writeOut(expression: string): string {
  return `[Console]::Out.Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes([string](${expression}))))`;
}

/** What a writeOut wrote. */
export function textOut(written: string): string {
  return Buffer.from(written.trim(), "base64").toString("utf8");
}
