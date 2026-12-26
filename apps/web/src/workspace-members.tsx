import { useRef, useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { sessionAtom } from "./auth-atoms.ts";
import { describeProblem, resultProblem } from "./auth-messages.ts";
import { can } from "./workspace-permissions.ts";
import {
  addMemberAtom,
  changeMemberRoleAtom,
  memberRowsFor,
  removeMemberAtom,
  transferOwnershipAtom,
  workspaceDetailFor,
  workspaceMembersFor,
} from "./workspace-atoms.ts";
import type { Member, WorkspaceRole } from "./workspace-api.ts";
import { Badge, ProblemNote, field, formatTime, muted } from "./ui.tsx";

export function WorkspaceMembers({ workspaceID }: { workspaceID: string }) {
  const detail = useAtomValue(workspaceDetailFor(workspaceID));
  const members = useAtomValue(workspaceMembersFor(workspaceID));
  const refresh = useAtomRefresh(workspaceMembersFor(workspaceID));
  const rows = useAtomValue(memberRowsFor(workspaceID));
  const session = useAtomValue(sessionAtom);
  const currentUserID =
    session._tag === "Success" && session.value !== null ? session.value.user.id : null;

  if (detail._tag === "Initial" || members._tag === "Initial")
    return <p role="status">Loading members…</p>;
  if (detail._tag === "Failure")
    return (
      <ProblemNote
        problem={
          resultProblem(detail) ?? {
            message: "Workspace details could not be loaded.",
            reauthorize: false,
          }
        }
      />
    );
  if (members._tag === "Failure") {
    return (
      <div>
        <ProblemNote
          problem={
            resultProblem(members) ?? {
              message: "Members could not be loaded.",
              reauthorize: false,
            }
          }
        />
        <button type="button" className="button mt-3" disabled={members.waiting} onClick={refresh}>
          Retry
        </button>
      </div>
    );
  }

  const role = detail.value.role;
  return (
    <section aria-labelledby="members-title">
      <p className="eyebrow mb-2">MEMBERS</p>
      <h2 id="members-title" className="workspace-title text-4xl">
        Members
      </h2>
      {can(role, "addMember") ? (
        <AddMemberForm workspaceID={workspaceID} owner={role === "owner"} />
      ) : null}
      <ul className="member-list mt-7">
        {members.value.map((member) => (
          <MemberRow
            key={member.user_id}
            workspaceID={workspaceID}
            member={member}
            actorRole={role}
            self={member.user_id === currentUserID}
            row={rows.get(member.user_id)}
          />
        ))}
      </ul>
      {can(role, "transferOwnership") ? (
        <TransferOwnership workspaceID={workspaceID} members={members.value} />
      ) : null}
    </section>
  );
}

function AddMemberForm({ workspaceID, owner }: { workspaceID: string; owner: boolean }) {
  const [username, setUsername] = useState("");
  const [role, setRole] = useState<"member" | "admin">("member");
  const addMember = addMemberAtom(workspaceID);
  const add = useAtomSet(addMember);
  const result = useAtomValue(addMember);
  const problem = resultProblem(result);
  const cleanUsername = username.trim().replace(/^@+/, "");

  return (
    <form
      className="add-member-form mt-6"
      onSubmit={(event) => {
        event.preventDefault();
        if (cleanUsername === "") return;
        add({ username: cleanUsername, role: owner ? role : "member" });
        setUsername("");
      }}
    >
      <div className="flex flex-wrap items-end gap-3">
        <label className="grid gap-1 text-sm">
          GitHub username
          <input
            className={field}
            value={username}
            onChange={(event) => setUsername(event.target.value)}
            placeholder="@teammate"
            required
          />
        </label>
        {owner ? (
          <label className="grid gap-1 text-sm">
            Role
            <select
              className={field}
              value={role}
              onChange={(event) => setRole(event.target.value === "admin" ? "admin" : "member")}
            >
              <option value="member">member</option>
              <option value="admin">admin</option>
            </select>
          </label>
        ) : null}
        <button
          type="submit"
          className="button button-primary"
          disabled={result.waiting || cleanUsername === ""}
        >
          {result.waiting ? "Adding…" : "Add member"}
        </button>
      </div>
      <p className={`mt-2 text-xs ${muted}`}>
        They must have signed in to SignalOps at least once. A leading @ is fine.
      </p>
      {problem && !result.waiting ? <ProblemNote problem={problem} className="mt-2" /> : null}
    </form>
  );
}

function MemberRow({
  workspaceID,
  member,
  actorRole,
  self,
  row,
}: {
  workspaceID: string;
  member: Member;
  actorRole: WorkspaceRole;
  self: boolean;
  row: { status: "pending" | "failed"; code?: string } | undefined;
}) {
  const [confirming, setConfirming] = useState(false);
  const removeButton = useRef<HTMLButtonElement>(null);
  const cancelConfirm = () => {
    setConfirming(false);
    requestAnimationFrame(() => removeButton.current?.focus());
  };
  const changeRole = useAtomSet(changeMemberRoleAtom);
  const remove = useAtomSet(removeMemberAtom);
  const pending = row?.status === "pending";
  const canChange = can(actorRole, "changeRoles") && member.role !== "owner" && !self;
  const canRemove =
    member.role !== "owner" &&
    (self || can(actorRole, member.role === "admin" ? "removeAdmin" : "removeMember"));

  return (
    <li>
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-3">
          <span className="font-medium">{member.name}</span>
          <span className={muted}>@{member.login}</span>
          {!member.active ? <Badge tone="danger">inactive</Badge> : null}
          {self ? <Badge tone="good">you</Badge> : null}
        </div>
        <p className={`mt-1 text-sm ${muted}`}>
          {member.role} · joined{" "}
          <time dateTime={member.joined_at}>{formatTime(member.joined_at)}</time>
          {pending ? " · saving…" : ""}
        </p>
        {row?.status === "failed" ? (
          <ProblemNote problem={describeProblem(row.code)} className="mt-2" />
        ) : null}
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        {canChange ? (
          <label className="sr-only sm:not-sr-only sm:text-sm">
            <span className="sr-only">Role for {member.login}</span>
            <select
              className={field}
              value={member.role}
              disabled={pending}
              onChange={(event) => {
                const role = event.target.value === "admin" ? "admin" : "member";
                if (role !== member.role) changeRole({ workspaceID, userID: member.user_id, role });
              }}
            >
              <option value="member">member</option>
              <option value="admin">admin</option>
            </select>
          </label>
        ) : null}
        {self && member.role !== "owner" ? (
          <button
            type="button"
            className="button"
            disabled={pending}
            onClick={() => remove({ workspaceID, userID: member.user_id, self: true })}
          >
            Leave workspace
          </button>
        ) : canRemove && !self ? (
          confirming ? (
            <>
              <button
                type="button"
                className="button button-danger"
                disabled={pending}
                onClick={() => {
                  cancelConfirm();
                  remove({ workspaceID, userID: member.user_id, self: false });
                }}
              >
                Confirm remove
              </button>
              <button type="button" className="button" autoFocus onClick={cancelConfirm}>
                Cancel
              </button>
            </>
          ) : (
            <button
              ref={removeButton}
              type="button"
              className="button button-danger"
              disabled={pending}
              onClick={() => setConfirming(true)}
            >
              Remove
            </button>
          )
        ) : null}
      </div>
    </li>
  );
}

function TransferOwnership({
  workspaceID,
  members,
}: {
  workspaceID: string;
  members: ReadonlyArray<Member>;
}) {
  const candidates = members.filter((member) => member.active && member.role !== "owner");
  const [target, setTarget] = useState("");
  const [confirming, setConfirming] = useState(false);
  const transferButton = useRef<HTMLButtonElement>(null);
  const cancelConfirm = () => {
    setConfirming(false);
    requestAnimationFrame(() => transferButton.current?.focus());
  };
  const transferOwnership = transferOwnershipAtom(workspaceID);
  const transfer = useAtomSet(transferOwnership);
  const result = useAtomValue(transferOwnership);
  const problem = resultProblem(result);
  const selected = candidates.find((member) => member.user_id === target);

  return (
    <div className="transfer-block mt-9">
      <h3 className="text-xl">Transfer ownership</h3>
      <p className={`mt-2 max-w-2xl text-sm ${muted}`}>
        The new owner gains full control. You become an admin and remain in the workspace.
      </p>
      {candidates.length === 0 ? (
        <p className={`mt-4 text-sm ${muted}`}>
          Add an active member before ownership can be transferred.
        </p>
      ) : (
        <div className="mt-4 flex flex-wrap items-end gap-3">
          <label className="grid gap-1 text-sm">
            New owner
            <select
              className={field}
              value={target}
              onChange={(event) => {
                setTarget(event.target.value);
                setConfirming(false);
              }}
            >
              <option value="">Choose a member</option>
              {candidates.map((member) => (
                <option key={member.user_id} value={member.user_id}>
                  {member.name} @{member.login}
                </option>
              ))}
            </select>
          </label>
          {confirming && selected ? (
            <>
              <button
                type="button"
                className="button button-danger"
                disabled={result.waiting}
                onClick={() => transfer({ userID: selected.user_id })}
              >
                {result.waiting ? "Transferring…" : `Transfer to @${selected.login}`}
              </button>
              <button
                type="button"
                className="button"
                autoFocus
                disabled={result.waiting}
                onClick={cancelConfirm}
              >
                Cancel
              </button>
            </>
          ) : (
            <button
              ref={transferButton}
              type="button"
              className="button button-danger"
              disabled={target === ""}
              onClick={() => setConfirming(true)}
            >
              Transfer ownership
            </button>
          )}
        </div>
      )}
      {confirming && selected ? (
        <p className="mt-3 text-sm" role="alert">
          Transfer ownership to {selected.name}? You become an admin.
        </p>
      ) : null}
      {problem && !result.waiting ? <ProblemNote problem={problem} className="mt-3" /> : null}
    </div>
  );
}
