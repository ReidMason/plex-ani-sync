import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { addMediaSource, useDiscoveredServers } from "@/api";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function AddServer({ onAdded }: { onAdded: () => void }) {
  const [url, setUrl] = useState("");
  const queryClient = useQueryClient();
  const add = useMutation({
    mutationFn: (address: string) => addMediaSource(address),
    onSuccess: () => {
      setUrl("");
      void queryClient.invalidateQueries({ queryKey: ["discovered-servers"] });
      onAdded();
    },
  });

  return (
    <div className="flex flex-col gap-4">
      <form
        className="flex flex-col gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          add.mutate(url);
        }}
      >
        <label htmlFor="server-url" className="text-sm font-medium">
          Plex server address
        </label>
        <div className="flex flex-col gap-2 sm:flex-row">
          <Input
            id="server-url"
            placeholder="192.168.1.5:32400 or plex.example.com"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
          />
          <Button type="submit" disabled={add.isPending || url.trim() === ""} className="shrink-0">
            {add.isPending ? "Checking server" : "Add server"}
          </Button>
        </div>
        {add.isError && <p className="text-sm text-destructive">{add.error.message}</p>}
      </form>
      <DiscoveredServers onPick={(address) => add.mutate(address)} disabled={add.isPending} />
    </div>
  );
}

function DiscoveredServers({ onPick, disabled }: { onPick: (url: string) => void; disabled: boolean }) {
  const servers = useDiscoveredServers();

  if (servers.isError || (servers.data && servers.data.length === 0)) return null;

  return (
    <div className="flex flex-col gap-2">
      <p className="text-sm font-medium">Servers on your Plex account</p>
      <ul className="flex flex-col gap-2">
        {servers.isPending && (
          <li className="rounded-md border px-3 py-2 text-sm text-muted-foreground">Checking…</li>
        )}
        {servers.data?.map((server) => {
          const reachableUrl = server.added ? null : server.reachableUrl;
          const status = server.added ? "Added" : server.reachableUrl ? null : "Not reachable from here";
          return (
            <li key={`${server.name}-${server.owned}`}>
              <button
                type="button"
                disabled={disabled || !reachableUrl}
                onClick={() => reachableUrl && onPick(reachableUrl)}
                className="flex w-full items-center justify-between gap-3 rounded-md border px-3 py-2 text-left text-sm enabled:hover:bg-accent disabled:cursor-not-allowed disabled:opacity-60"
              >
                <span>
                  {server.name}
                  <span className="ml-2 text-muted-foreground">{server.owned ? "Owned" : "Shared"}</span>
                </span>
                {status && <span className="text-muted-foreground">{status}</span>}
              </button>
            </li>
          );
        })}
      </ul>
    </div>
  );
}
