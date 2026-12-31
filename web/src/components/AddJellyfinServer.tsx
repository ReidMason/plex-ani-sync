import { useMutation } from "@tanstack/react-query";
import { useState } from "react";

import { addJellyfinServer } from "@/api";
import { Alert, Button, Field, Input } from "@reidmason/ui";

export function AddJellyfinServer({ onAdded }: { onAdded: () => void }) {
  const [url, setUrl] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const add = useMutation({
    mutationFn: addJellyfinServer,
    onSuccess: () => {
      setUrl("");
      setUsername("");
      setPassword("");
      onAdded();
    },
  });

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        add.mutate({ url, username, password });
      }}
    >
      <Field label="Jellyfin server address">
        <Input placeholder="192.168.1.5:8096 or jellyfin.example.com" value={url} onChange={(e) => setUrl(e.target.value)} />
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Username">
          <Input autoComplete="off" value={username} onChange={(e) => setUsername(e.target.value)} />
        </Field>
        <Field label="Password" hint="Used once to sign in, and never stored.">
          <Input type="password" autoComplete="off" value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
      </div>
      {add.isError && <Alert variant="destructive">{add.error.message}</Alert>}
      <Button type="submit" className="self-start" disabled={add.isPending || url.trim() === "" || username.trim() === ""}>
        {add.isPending ? "Signing in" : "Add server"}
      </Button>
    </form>
  );
}
