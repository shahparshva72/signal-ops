import assert from "node:assert/strict";
import test from "node:test";
import { orderedSections } from "./analysis-sections.ts";

test("analysis sections render in reading order, whatever order the API returns", () => {
  const sections = orderedSections({
    database: "pg",
    references: "README.md",
    extra: "later",
    product: "app",
    architecture: "api",
  });
  assert.deepEqual(
    sections.map(([key]) => key),
    ["product", "architecture", "database", "references", "extra"],
  );
});
