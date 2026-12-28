import assert from "node:assert/strict";
import { test } from "node:test";
import { readTheme, resolveTheme, themeKey } from "./theme.ts";

test("theme preferences accept only supported persisted values", () => {
  for (const value of ["light", "dark"] as const) {
    assert.equal(
      readTheme(() => ({
        getItem: (key) => {
          assert.equal(key, themeKey);
          return value;
        },
      })),
      value,
    );
  }
  for (const value of [null, "system", "", "invalid"]) {
    assert.equal(
      readTheme(() => ({ getItem: () => value })),
      "system",
    );
  }
});

test("missing or blocked browser storage falls back to system", () => {
  assert.equal(
    readTheme(() => undefined),
    "system",
  );
  assert.equal(
    readTheme(() => {
      throw new Error("Storage blocked");
    }),
    "system",
  );
});

test("explicit themes override OS preference; system follows it", () => {
  assert.equal(resolveTheme("system", true), "dark");
  assert.equal(resolveTheme("system", false), "light");
  assert.equal(resolveTheme("light", true), "light");
  assert.equal(resolveTheme("dark", false), "dark");
});
