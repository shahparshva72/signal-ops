import { useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { resultProblem } from "./auth-messages.ts";
import { can } from "./workspace-permissions.ts";
import {
  deleteWorkspaceAtom,
  detailOverlayFor,
  updateWorkspaceAtom,
  workspaceDetailFor,
  workspaceDetailViewFor,
} from "./workspace-atoms.ts";
import type { WorkspaceDetail } from "./workspace-api.ts";
import { ProblemNote, field, muted } from "./ui.tsx";

export function WorkspaceSettings({ workspaceID }: { workspaceID: string }) {
  const detail = useAtomValue(workspaceDetailViewFor(workspaceID));
  const refresh = useAtomRefresh(workspaceDetailFor(workspaceID));

  if (detail._tag === "Initial") return <p role="status">Loading settings…</p>;
  if (detail._tag === "Failure") {
    return (
      <div>
        <ProblemNote
          problem={
            resultProblem(detail) ?? {
              message: "Settings could not be loaded.",
              reauthorize: false,
            }
          }
        />
        <button type="button" className="button mt-3" disabled={detail.waiting} onClick={refresh}>
          Retry
        </button>
      </div>
    );
  }
  return <SettingsForm workspaceID={workspaceID} detail={detail.value} />;
}

function SettingsForm({ workspaceID, detail }: { workspaceID: string; detail: WorkspaceDetail }) {
  const overlay = useAtomValue(detailOverlayFor(workspaceID));
  const updateWorkspace = updateWorkspaceAtom(workspaceID);
  const update = useAtomSet(updateWorkspace, { mode: "promiseExit" });
  const result = useAtomValue(updateWorkspace);
  const editable = can(detail.role, "updateSettings");
  // null means untouched: the field follows the server value, so a refetch that
  // brings in someone else's change is shown and never written back as ours.
  const [nameEdit, setName] = useState<string | null>(null);
  const [descriptionEdit, setDescription] = useState<string | null>(null);
  const name = nameEdit ?? detail.name;
  const description = descriptionEdit ?? detail.description;
  const problem = resultProblem(result);
  const saving = result.waiting || overlay !== null;

  return (
    <section aria-labelledby="settings-title">
      <p className="eyebrow mb-2">SETTINGS</p>
      <h2 id="settings-title" className="workspace-title text-4xl">
        Workspace settings
      </h2>
      <form
        className="mt-7 grid max-w-2xl gap-4"
        onSubmit={(event) => {
          event.preventDefault();
          if (!editable) return;
          const changes: { name?: string; description?: string } = {};
          if (nameEdit !== null && name.trim() !== detail.name) changes.name = name.trim();
          if (descriptionEdit !== null && description.trim() !== detail.description)
            changes.description = description.trim();
          const clearEdits = () => {
            setName(null);
            setDescription(null);
          };
          if (changes.name === undefined && changes.description === undefined) return clearEdits();
          // Keep the edits on failure so nothing typed is lost.
          void update(changes).then((exit) => {
            if (exit._tag === "Success") clearEdits();
          });
        }}
      >
        <label className="grid gap-1 text-sm">
          Name
          <input
            className={field}
            value={editable ? name : detail.name}
            disabled={!editable || saving}
            onChange={(event) => setName(event.target.value)}
            maxLength={80}
            required
          />
        </label>
        <label className="grid gap-1 text-sm">
          Description
          <textarea
            className={field}
            value={editable ? description : detail.description}
            disabled={!editable || saving}
            onChange={(event) => setDescription(event.target.value)}
            maxLength={500}
            rows={4}
          />
        </label>
        {editable ? (
          <div className="flex items-center gap-3">
            <button
              type="submit"
              className="button button-primary"
              disabled={saving || name.trim() === ""}
            >
              {saving ? "Saving…" : "Save settings"}
            </button>
            {overlay !== null ? (
              <span role="status" className={`text-sm ${muted}`}>
                Saving your change…
              </span>
            ) : null}
          </div>
        ) : (
          <p className={`text-sm ${muted}`}>
            Your member role can read these settings but cannot change them.
          </p>
        )}
        {problem && !result.waiting ? <ProblemNote problem={problem} /> : null}
      </form>
      <dl className="settings-facts mt-8">
        <div>
          <dt>Slug</dt>
          <dd>
            <code>{detail.slug}</code> <span className={muted}>— never changes</span>
          </dd>
        </div>
        <div>
          <dt>Owner</dt>
          <dd>
            {detail.owner.name} @{detail.owner.login}
          </dd>
        </div>
      </dl>
      {can(detail.role, "deleteWorkspace") ? (
        <DangerZone workspaceID={workspaceID} slug={detail.slug} />
      ) : null}
    </section>
  );
}

function DangerZone({ workspaceID, slug }: { workspaceID: string; slug: string }) {
  const [confirmation, setConfirmation] = useState("");
  const deleteWorkspaceForID = deleteWorkspaceAtom(workspaceID);
  const deleteWorkspace = useAtomSet(deleteWorkspaceForID);
  const result = useAtomValue(deleteWorkspaceForID);
  const problem = resultProblem(result);

  return (
    <div className="danger-zone mt-10">
      <h3 className="text-xl">Delete workspace</h3>
      <p className={`mt-2 max-w-2xl text-sm ${muted}`}>
        Associations, memberships, and workspace history are deleted. GitHub repositories and
        installations are untouched.
      </p>
      <label className="mt-4 grid max-w-sm gap-1 text-sm">
        <span>
          Type <code>{slug}</code> to enable deletion
        </span>
        <input
          className={field}
          value={confirmation}
          onChange={(event) => setConfirmation(event.target.value)}
          autoComplete="off"
        />
      </label>
      <button
        type="button"
        className="button button-danger mt-4"
        disabled={confirmation !== slug || result.waiting}
        onClick={() => deleteWorkspace({ confirmSlug: slug })}
      >
        {result.waiting ? "Deleting…" : "Delete this workspace"}
      </button>
      {problem && !result.waiting ? <ProblemNote problem={problem} className="mt-3" /> : null}
    </div>
  );
}
