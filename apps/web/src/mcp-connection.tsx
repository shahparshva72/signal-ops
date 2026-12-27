import { useState } from "react";
import { field, muted } from "./ui.tsx";

export function connectionInput(form: FormData) {
  const text = (key: string) => String(form.get(key) ?? "").trim();
  const lines = (key: string) =>
    text(key)
      .split("\n")
      .map((v) => v.trim())
      .filter(Boolean);
  const transport = text("transport");
  if (transport === "legacy") return { profile: text("profile"), token: text("token") };
  return {
    token: text("token"),
    connection:
      transport === "https"
        ? { transport, endpoint: text("endpoint") }
        : { transport, package: text("package"), args: lines("args"), hosts: lines("hosts") },
  };
}

export function ConnectionFields({ profiles = [] }: { profiles?: readonly string[] }) {
  const [transport, setTransport] = useState("https");
  return (
    <>
      <label>
        Transport
        <select
          name="transport"
          className={field + " block w-full"}
          value={transport}
          onChange={(e) => setTransport(e.target.value)}
        >
          <option value="https">Streamable HTTP</option>
          <option value="npm">Local process in Sprite · npm</option>
          <option value="python">Local process in Sprite · Python</option>
          {profiles.length > 0 ? <option value="legacy">Existing deployment profile</option> : null}
        </select>
      </label>
      {transport === "legacy" ? (
        <label>
          Profile
          <select className={field} name="profile">
            {profiles.map((name) => (
              <option key={name}>{name}</option>
            ))}
          </select>
        </label>
      ) : transport === "https" ? (
        <label>
          Public HTTPS server URL
          <input
            className={field + " block w-full"}
            name="endpoint"
            required
            type="url"
            pattern="https://.+"
            maxLength={2048}
            placeholder="https://mcp.example.org/mcp"
          />
        </label>
      ) : (
        <>
          <label>
            Reviewed package with exact version
            <input
              className={field + " block w-full"}
              required
              name="package"
              key={transport}
              placeholder={transport === "npm" ? "@org/server@1.2.3" : "server==1.2.3"}
            />
          </label>
          <label>
            Arguments, one per line
            <textarea name="args" className={field + " block w-full"} />
          </label>
          <label>
            Allowed HTTPS hostnames, one per line
            <textarea
              name="hosts"
              className={field + " block w-full"}
              placeholder="api.example.org"
            />
          </label>
          <p className={muted}>
            This runs third-party code in a disposable Sprite. Only install packages you trust. The
            process receives the token as MCP_TOKEN.
          </p>
        </>
      )}
      <label>
        Connector token (optional)
        <input
          name="token"
          type="password"
          maxLength={4096}
          autoComplete="new-password"
          className={field + " block w-full"}
          placeholder="Read-only credential"
        />
      </label>
      <p className={muted}>
        Use a scoped credential. Keep secrets out of URLs and arguments. Connection tests use Sprite
        compute.
      </p>
    </>
  );
}
