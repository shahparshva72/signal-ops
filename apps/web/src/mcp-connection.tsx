import { useState } from "react";
import { fieldLabel, formHint } from "./ui.tsx";
import { Input } from "./components/ui/input.tsx";
import { NativeSelect } from "./components/ui/native-select.tsx";
import { Textarea } from "./components/ui/textarea.tsx";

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
      <label className={fieldLabel}>
        Transport
        <NativeSelect
          name="transport"
          className="w-full"
          value={transport}
          onChange={(e) => setTransport(e.target.value)}
        >
          <option value="https">Streamable HTTP</option>
          <option value="npm">Local process in Sprite · npm</option>
          <option value="python">Local process in Sprite · Python</option>
          {profiles.length > 0 ? <option value="legacy">Existing deployment profile</option> : null}
        </NativeSelect>
      </label>
      {transport === "legacy" ? (
        <label className={fieldLabel}>
          Profile
          <NativeSelect className="w-full" name="profile">
            {profiles.map((name) => (
              <option key={name}>{name}</option>
            ))}
          </NativeSelect>
        </label>
      ) : transport === "https" ? (
        <label className={fieldLabel}>
          Public HTTPS server URL
          <Input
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
          <label className={fieldLabel}>
            Reviewed package with exact version
            <Input
              required
              name="package"
              key={transport}
              placeholder={transport === "npm" ? "@org/server@1.2.3" : "server==1.2.3"}
            />
          </label>
          <label className={fieldLabel}>
            Arguments, one per line
            <Textarea name="args" />
          </label>
          <label className={fieldLabel}>
            Allowed HTTPS hostnames, one per line
            <Textarea name="hosts" placeholder="api.example.org" />
          </label>
          <p className={formHint}>
            This runs third-party code in a disposable Sprite. Only install packages you trust. The
            process receives the token as MCP_TOKEN.
          </p>
        </>
      )}
      <label className={fieldLabel}>
        Connector token (optional)
        <Input
          name="token"
          type="password"
          maxLength={4096}
          autoComplete="new-password"
          placeholder="Read-only credential"
        />
      </label>
      <p className={formHint}>
        Use a scoped credential. Keep secrets out of URLs and arguments. Connection tests use Sprite
        compute.
      </p>
    </>
  );
}
