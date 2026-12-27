import { test } from "node:test";
import assert from "node:assert/strict";
import { resetOnSuccess } from "./form-submit.ts";

test("a rejected connector mutation preserves the draft including credentials", async () => {
  let resets = 0;
  const form = {
    reset: () => {
      resets++;
    },
  };
  await resetOnSuccess(form, Promise.resolve({ _tag: "Failure" }));
  assert.equal(resets, 0);
  const done = resetOnSuccess(form, Promise.resolve({ _tag: "Success" }));
  assert.equal(resets, 0);
  await done;
  assert.equal(resets, 1);
});
