import { useMutation } from "@tanstack/react-query";
import { useState } from "react";

import { type JellyfinServer, type JellyfinTarget, signInToJellyfin } from "@/api";
import { JellyfinQuickConnect } from "@/components/JellyfinQuickConnect";
import { Alert, Button, Field, Input } from "@reidmason/ui";

interface SignInProps {
  target: JellyfinTarget;
  submitLabel: string;
  onSignedIn: () => void;
}

export function JellyfinSignIn({ server, ...signIn }: SignInProps & { server: JellyfinServer }) {
  const [prefersPassword, setPrefersPassword] = useState(false);
  const [disabledNotice, setDisabledNotice] = useState<string>();
  if (!server.quickConnectEnabled) return <PasswordSignIn {...signIn} />;
  if (disabledNotice)
    return (
      <>
        <Alert variant="destructive">{disabledNotice}</Alert>
        <PasswordSignIn {...signIn} />
      </>
    );
  return (
    <>
      {prefersPassword ? (
        <PasswordSignIn {...signIn} />
      ) : (
        <JellyfinQuickConnect target={signIn.target} serverUrl={server.url} onApproved={signIn.onSignedIn} onDisabled={setDisabledNotice} />
      )}
      <Button variant="ghost" size="sm" className="self-start text-muted-foreground" onClick={() => setPrefersPassword((v) => !v)}>
        {prefersPassword ? "Use Quick Connect instead" : "Use a password instead"}
      </Button>
    </>
  );
}

function PasswordSignIn({ target, submitLabel, onSignedIn }: SignInProps) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const signIn = useMutation({
    mutationFn: (credentials: { username: string; password: string }) => signInToJellyfin(target, credentials),
    onSuccess: onSignedIn,
  });

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        signIn.mutate({ username, password });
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
      {signIn.isError && <Alert variant="destructive">{signIn.error.message}</Alert>}
      <Button type="submit" className="self-start" disabled={signIn.isPending || username.trim() === ""}>
        {signIn.isPending ? "Signing in" : submitLabel}
      </Button>
    </form>
  );
}
