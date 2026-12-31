import { useMutation } from "@tanstack/react-query";
import { useState } from "react";

import { addJellyfinServer, checkJellyfinServer } from "@/api";
import { JellyfinQuickConnect } from "@/components/JellyfinQuickConnect";
import { Alert, Button, Field, Input } from "@reidmason/ui";

export function AddJellyfinServer({ onAdded }: { onAdded: () => void }) {
  const [url, setUrl] = useState("");
  const [prefersPassword, setPrefersPassword] = useState(false);
  const check = useMutation({ mutationFn: checkJellyfinServer });
  const changeUrl = (next: string) => {
    setUrl(next);
    setPrefersPassword(false);
    check.reset();
  };
  const finish = () => {
    changeUrl("");
    onAdded();
  };
  const quickConnectEnabled = check.data?.quickConnectEnabled ?? false;

  return (
    <div className="flex flex-col gap-4">
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (!check.data) check.mutate(url);
        }}
      >
        <Field label="Jellyfin server address">
          <Input placeholder="192.168.1.5:8096 or jellyfin.example.com" value={url} onChange={(e) => changeUrl(e.target.value)} />
        </Field>
        {check.isError && <Alert variant="destructive">{check.error.message}</Alert>}
        {!check.data && (
          <Button type="submit" className="self-start" disabled={check.isPending || url.trim() === ""}>
            {check.isPending ? "Checking server" : "Continue"}
          </Button>
        )}
      </form>
      {check.data &&
        (quickConnectEnabled && !prefersPassword ? (
          <JellyfinQuickConnect url={url} onApproved={finish} />
        ) : (
          <PasswordSignIn url={url} onSignedIn={finish} />
        ))}
      {quickConnectEnabled && (
        <Button variant="ghost" size="sm" className="self-start text-muted-foreground" onClick={() => setPrefersPassword((v) => !v)}>
          {prefersPassword ? "Use Quick Connect instead" : "Use a password instead"}
        </Button>
      )}
    </div>
  );
}

function PasswordSignIn({ url, onSignedIn }: { url: string; onSignedIn: () => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const add = useMutation({ mutationFn: addJellyfinServer, onSuccess: onSignedIn });

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        add.mutate({ url, username, password });
      }}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Username">
          <Input autoComplete="off" value={username} onChange={(e) => setUsername(e.target.value)} />
        </Field>
        <Field label="Password" hint="Used once to sign in, and never stored.">
          <Input type="password" autoComplete="off" value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
      </div>
      {add.isError && <Alert variant="destructive">{add.error.message}</Alert>}
      <Button type="submit" className="self-start" disabled={add.isPending || username.trim() === ""}>
        {add.isPending ? "Signing in" : "Add server"}
      </Button>
    </form>
  );
}
