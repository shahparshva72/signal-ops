import assert from "node:assert/strict";
import { test } from "node:test";
import { sectionFromHash, sections } from "./navigation.ts";

test("all existing section hashes stay navigable", () => {
  for (const key of Object.keys(sections)) assert.equal(sectionFromHash(`#${key}`), key);
});

test("unknown hashes and object prototype keys fall back to overview", () => {
  for (const hash of [
    "",
    "#",
    "#unknown",
    "#toString",
    "#__proto__",
    "#constructor",
    "#SIGNALS",
    "##members",
  ]) {
    assert.equal(sectionFromHash(hash), "overview");
  }
});
