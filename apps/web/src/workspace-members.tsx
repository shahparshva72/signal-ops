import { useState } from "react";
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
import { Badge, PageHeader, ProblemNote, fieldLabel, formatTime, muted } from "./ui.tsx";
import { ConfirmAction } from "./workspace-ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Card, CardContent, CardHeader, CardTitle } from "./components/ui/card.tsx";
import { Input } from "./components/ui/input.tsx";
import { NativeSelect } from "./components/ui/native-select.tsx";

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
        <Button
          type="button"
          variant="outline"
          className="mt-3"
          disabled={members.waiting}
          onClick={refresh}
        >
          Retry
        </Button>
      </div>
    );
  }

  const role = detail.value.role;
  return (
    <section aria-labelledby="members-title" className="space-y-7">
      <PageHeader
        eyebrow="Members"
        title="Members"
        titleID="members-title"
        description="Control who can read workspace data and who can manage repositories, integrations, and settings."
      />
      {can(role, "addMember") ? (
        <AddMemberForm workspaceID={workspaceID} owner={role === "owner"} />
      ) : null}
      <ul className="divide-y divide-border rounded-xl border bg-card px-5 shadow-xs">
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
      className="mt-6 rounded-xl border bg-card p-5 shadow-xs"
      onSubmit={(event) => {
        event.preventDefault();
        if (cleanUsername === "") return;
        add({ username: cleanUsername, role: owner ? role : "member" });
        setUsername("");
      }}
    >
      <div className="flex flex-wrap items-end gap-3">
        <label className={fieldLabel}>
          GitHub username
          <Input
            className="w-56"
            value={username}
            onChange={(event) => setUsername(event.target.value)}
            placeholder="@teammate"
            required
          />
        </label>
        {owner ? (
          <label className={fieldLabel}>
            Role
            <NativeSelect
              value={role}
              onChange={(event) => setRole(event.target.value === "admin" ? "admin" : "member")}
            >
              <option value="member">member</option>
              <option value="admin">admin</option>
            </NativeSelect>
          </label>
        ) : null}
        <Button type="submit" disabled={result.waiting || cleanUsername === ""}>
          {result.waiting ? "Adding…" : "Add member"}
        </Button>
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
  const changeRole = useAtomSet(changeMemberRoleAtom);
  const remove = useAtomSet(removeMemberAtom);
  const pending = row?.status === "pending";
  const canChange = can(actorRole, "changeRoles") && member.role !== "owner" && !self;
  const canRemove =
    member.role !== "owner" &&
    (self || can(actorRole, member.role === "admin" ? "removeAdmin" : "removeMember"));

  return (
    <li className="flex flex-col justify-between gap-4 py-5 sm:flex-row sm:items-start">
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
            <NativeSelect
              value={member.role}
              disabled={pending}
              onChange={(event) => {
                const role = event.target.value === "admin" ? "admin" : "member";
                if (role !== member.role) changeRole({ workspaceID, userID: member.user_id, role });
              }}
            >
              <option value="member">member</option>
              <option value="admin">admin</option>
            </NativeSelect>
          </label>
        ) : null}
        {self && member.role !== "owner" ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={pending}
            onClick={() => remove({ workspaceID, userID: member.user_id, self: true })}
          >
            Leave workspace
          </Button>
        ) : canRemove && !self ? (
          <ConfirmAction
            trigger={
              <Button type="button" variant="destructive" size="sm" disabled={pending}>
                Remove
              </Button>
            }
            title={`Remove @${member.login}?`}
            description={`${member.name} will lose access to this workspace. Their GitHub account is not changed.`}
            confirmLabel="Remove member"
            busy={pending}
            onConfirm={() => remove({ workspaceID, userID: member.user_id, self: false })}
          />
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
  const transferOwnership = transferOwnershipAtom(workspaceID);
  const transfer = useAtomSet(transferOwnership);
  const result = useAtomValue(transferOwnership);
  const problem = resultProblem(result);
  const selected = candidates.find((member) => member.user_id === target);

  return (
    <Card className="mt-9">
      <CardHeader>
        <CardTitle role="heading" aria-level={3}>
          Transfer ownership
        </CardTitle>
      </CardHeader>
      <CardContent>
        <p className={`max-w-2xl text-sm ${muted}`}>
          The new owner gains full control. You become an admin and remain in the workspace.
        </p>
        {candidates.length === 0 ? (
          <p className={`mt-4 text-sm ${muted}`}>
            Add an active member before ownership can be transferred.
          </p>
        ) : (
          <div className="mt-4 flex flex-wrap items-end gap-3">
            <label className={fieldLabel}>
              New owner
              <NativeSelect value={target} onChange={(event) => setTarget(event.target.value)}>
                <option value="">Choose a member</option>
                {candidates.map((member) => (
                  <option key={member.user_id} value={member.user_id}>
                    {member.name} @{member.login}
                  </option>
                ))}
              </NativeSelect>
            </label>
            <ConfirmAction
              trigger={
                <Button type="button" variant="destructive" disabled={target === ""}>
                  Transfer ownership
                </Button>
              }
              title={selected ? `Transfer ownership to @${selected.login}?` : "Transfer ownership?"}
              description="The new owner gains full control. You become an admin and remain in the workspace."
              confirmLabel={selected ? `Transfer to @${selected.login}` : "Transfer ownership"}
              pendingLabel="Transferring…"
              busy={result.waiting}
              onConfirm={() => {
                if (selected) transfer({ userID: selected.user_id });
              }}
            />
          </div>
        )}
        {problem && !result.waiting ? <ProblemNote problem={problem} className="mt-3" /> : null}
      </CardContent>
    </Card>
  );
}
