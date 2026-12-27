import assert from "node:assert/strict";
import { test } from "node:test";
import { signalContext } from "./signal-context.ts";

test("triage surfaces exact matches and preserves reading order for ties", () => {
  const memory = {
    database: "Postgres stores parcels",
    product: "Parcel tracking",
    endpoints: "GET /parcels",
  };
  const ranked = signalContext("ERROR: Postgres timeout on parcels", memory);
  assert.deepEqual(
    ranked.map((entry) => entry.section),
    ["database", "endpoints", "product"],
  );
  assert.deepEqual(ranked[0]?.matches, ["postgres", "parcels"]);
  assert.equal(signalContext("created", memory)[0]?.section, "product");
});
