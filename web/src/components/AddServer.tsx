import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { type DiscoveredServer, addMediaSource, useDiscoveredServers } from "@/api";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function AddServer({ onAdded }: { onAdded: () => void }) {
  const [url, setUrl] = useState("");
  const queryClient = useQueryClient();
  const add = useMutation({
    mutationFn: addMediaSource,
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

type ServerState = { kind: "pickable"; url: string } | { kind: "added"; label: string } | { kind: "unreachable"; label: string };

function serverState(server: DiscoveredServer): ServerState {
  if (server.added) return { kind: "added", label: "Added" };
  if (server.reachableUrl) return { kind: "pickable", url: server.reachableUrl };
  return { kind: "unreachable", label: "Not reachable from here" };
}

function DiscoveredServers({ onPick, disabled }: { onPick: (url: string) => void; disabled: boolean }) {
  const servers = useDiscoveredServers();
  const [showHelp, setShowHelp] = useState(false);
  const hasUnreachable = servers.data?.some((server) => serverState(server).kind === "unreachable");

  if (servers.isError || (servers.data && servers.data.length === 0)) return null;

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between">
        <p className="text-sm font-medium">Servers on your Plex account</p>
        <div className="flex items-center gap-2">
          {hasUnreachable && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              aria-expanded={showHelp}
              aria-label="Why is a server not reachable?"
              onClick={() => setShowHelp((v) => !v)}
            >
              ⓘ
            </Button>
          )}
        <Button type="button" variant="outline" size="sm" disabled={servers.isFetching} onClick={() => void servers.refetch()}>
          {servers.isFetching ? "Scanning…" : "Rescan"}
        </Button>
        </div>
      </div>
      {hasUnreachable && showHelp && (
        <div className="rounded-md border bg-accent/40 px-3 py-2 text-sm text-muted-foreground">
          <p>Only servers on this app's local network are detected. If your server shows as not reachable:</p>
          <ul className="ml-4 mt-1 list-disc">
            <li>
              In the server's Plex settings under Network, set "Custom server access URLs" to{" "}
              <code>http://&lt;server-lan-ip&gt;:32400</code>, or run the server with host networking so it advertises its
              LAN address.
            </li>
            <li>Plex may list a custom URL as non-local, in which case it is still not detected. Add the server by address instead.</li>
          </ul>
        </div>
      )}
      <ul className="flex flex-col gap-2">
        {servers.isPending && (
          <li className="rounded-md border px-3 py-2 text-sm text-muted-foreground">Checking…</li>
        )}
        {servers.data?.map((server) => {
          const state = serverState(server);
          return (
            <li key={server.id}>
              <button
                type="button"
                disabled={disabled || state.kind !== "pickable"}
                onClick={() => state.kind === "pickable" && onPick(state.url)}
                className="flex w-full items-center justify-between gap-3 rounded-md border px-3 py-2 text-left text-sm enabled:hover:bg-accent disabled:cursor-not-allowed disabled:opacity-60"
              >
                <span>
                  {server.name}
                  <span className="ml-2 text-muted-foreground">{server.owned ? "Owned" : "Shared"}</span>
                </span>
                {state.kind !== "pickable" && <span className="text-muted-foreground">{state.label}</span>}
              </button>
            </li>
          );
        })}
      </ul>
    </div>
  );
}
