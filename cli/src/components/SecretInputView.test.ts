import assert from "node:assert/strict";
import { PassThrough } from "node:stream";
import test from "node:test";
import { setTimeout } from "node:timers/promises";
import { renderSync } from "ink";
import { createElement } from "react";
import SecretInputView, { formatSecretInputValue } from "./SecretInputView.js";
import { parseSecretRequest, type SecretValues } from "../../../shared/chat-protocol/secretRequest.js";
import { formatToolOutputLines } from "../utils/timelineFormat.js";

test("secret masking counts Unicode code points and allows explicit reveal", () => {
  assert.equal(formatSecretInputValue("π😀", true, false), "••");
  assert.equal(formatSecretInputValue("π😀", true, true), "π😀");
  assert.equal(formatSecretInputValue("user", false, false), "user");
});

test("secret entry masks sensitive fields and sends all values after navigating the form", async () => {
  const stdin = Object.assign(new PassThrough(), { isTTY: true, setRawMode() {}, ref() {}, unref() {} });
  const stdout = Object.assign(new PassThrough(), { columns: 80, rows: 24 });
  const stderr = new PassThrough();
  let output = "";
  stdout.on("data", (chunk: Buffer) => { output += chunk.toString(); });
  const request = parseSecretRequest({
    label: "Sign in", reason: "Authenticate",
    fields: [{ name: "user", label: "Username", sensitive: false }, { name: "pin", label: "PIN" }, { name: "extra", label: "Extra", required: false }],
  })!;
  const submissions: (SecretValues | null)[] = [];
  const view = renderSync(createElement(SecretInputView, {
    request, columns: 80, onSubmit: (values) => { submissions.push(values && { ...values }); return true; },
  }), {
    stdin: stdin as unknown as NodeJS.ReadStream,
    stdout: stdout as unknown as NodeJS.WriteStream,
    stderr: stderr as unknown as NodeJS.WriteStream,
    exitOnCtrlC: false, patchConsole: false,
  });
  async function key(input: string) {
    stdin.write(input);
    await setTimeout(40);
  }
  try {
    await setTimeout(50);
    await key("sample-user");
    await key("\t");
    await key("test-only-pin");
    assert.match(output, /sample-user/);
    assert.match(output, /•••/);
    assert.doesNotMatch(output, /test-only-pin/);
    await key("\r");
    assert.match(output, /Extra \(optional\)/);
    await key("\r");
    assert.equal(submissions[0]?.extra, undefined);
    assert.equal(submissions[0]?.user, "sample-user");
    assert.equal(submissions[0]?.pin, "test-only-pin");
    await key("\u001b[27u");
    assert.equal(submissions[1], null);
  } finally {
    view.unmount();
    view.cleanup();
    stdin.destroy();
    stdout.destroy();
    stderr.destroy();
  }
});

test("secret timeline output displays only the safe status", () => {
  const lines = formatToolOutputLines({
    kind: "tool", toolName: "request_secret", status: "completed",
    output: "unexpected plaintext", content: "",
  }, 80, true);
  assert.match(lines.join("\n"), /Saved in a local temporary file/);
  assert.doesNotMatch(lines.join("\n"), /unexpected/);
});
