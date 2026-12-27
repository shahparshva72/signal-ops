// Capture the form synchronously. Failed or interrupted requests keep the draft.
export async function resetOnSuccess(
  form: Pick<HTMLFormElement, "reset">,
  result: Promise<{ readonly _tag: string }>,
) {
  if ((await result)._tag === "Success") form.reset();
}
