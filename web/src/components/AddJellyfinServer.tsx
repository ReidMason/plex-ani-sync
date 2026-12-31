import { useMutation } from "@tanstack/react-query";
import { useState } from "react";

import { checkJellyfinServer } from "@/api";
import { JellyfinSignIn } from "@/components/JellyfinSignIn";
import { Alert, Button, Field, Input } from "@reidmason/ui";

export function AddJellyfinServer({ onAdded }: { onAdded: () => void }) {
  const [url, setUrl] = useState("");
  const check = useMutation({ mutationFn: checkJellyfinServer, onSuccess: (server) => setUrl(server.url) });
  const changeUrl = (next: string) => {
    setUrl(next);
    check.reset();
  };
  const finish = () => {
    changeUrl("");
    onAdded();
  };

  return (
    <div className="flex flex-col gap-4">
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (!check.data) check.mutate({ url });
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
      {check.data && (
        <JellyfinSignIn target={{ url: check.data.url }} server={check.data} submitLabel="Add server" onSignedIn={finish} />
      )}
    </div>
  );
}
