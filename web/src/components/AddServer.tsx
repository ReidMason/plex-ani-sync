import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { type DiscoveredServer, type ServerConnection, addMediaSource, removeMediaSource, useDiscoveredServers } from "@/api";
import { Alert, Button, Field, Input, InlineCode, List, ListItem, ListItemBody, ListItemTrailing, Skeleton, SwapFade, Text, Tooltip } from "@reidmason/ui";

export function AddServer({ onAdded }: { onAdded: () => void }) {
  const [url, setUrl] = useState("");
  const [manualOpen, setManualOpen] = useState(false);
  const queryClient = useQueryClient();
  const servers = useDiscoveredServers();
  const updateServers = (update: (server: DiscoveredServer) => DiscoveredServer) =>
    queryClient.setQueryData<DiscoveredServer[]>(["discovered-servers"], (list) => list?.map(update));
  const add = useMutation({
    mutationFn: addMediaSource,
    onSuccess: (source) => {
      setUrl("");
      updateServers((server) =>
        server.connections.some((connection) => sameAddress(connection.url, source.url))
          ? { ...server, mediaSourceId: source.id, mediaSourceUrl: source.url }
          : server,
      );
      onAdded();
    },
  });
  const remove = useMutation({
    mutationFn: removeMediaSource,
    onSuccess: (_, id) => {
      updateServers((server) => (server.mediaSourceId === id ? { ...server, mediaSourceId: null, mediaSourceUrl: null } : server));
      onAdded();
    },
  });
  const busy = add.isPending || remove.isPending;
  const hasDiscovery = !servers.isError && !(servers.data && servers.data.length === 0);

  if (servers.isPending)
    return (
      <div role="status" aria-label="Checking for Plex servers" className="flex flex-col gap-4">
        <Skeleton className="h-8 w-full" />
        <Skeleton className="h-16 w-full" />
        <Skeleton className="h-8 w-52" />
      </div>
    );

  return (
    <SwapFade swapKey="ready" className="flex flex-col gap-4">
      {hasDiscovery && (
        <DiscoveredServers
          servers={servers}
          disabled={busy}
          onAdd={(address) => add.mutate(address)}
          onRemove={(id) => remove.mutate(id)}
        />
      )}
      {remove.isError && <Alert variant="destructive">{remove.error.message}</Alert>}
      {hasDiscovery && !manualOpen ? (
        <Button variant="ghost" size="sm" className="self-start text-muted-foreground" onClick={() => setManualOpen(true)}>
          Server not listed? Add by address
        </Button>
      ) : (
        <form
          className="flex flex-col gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            add.mutate(url);
          }}
        >
          <Field label="Plex server address">
            <div className="flex flex-col gap-2 sm:flex-row">
              <Input placeholder="192.168.1.5:32400 or plex.example.com" value={url} onChange={(e) => setUrl(e.target.value)} />
              <Button type="submit" disabled={busy || url.trim() === ""} className="shrink-0">
                {add.isPending ? "Checking server" : "Add server"}
              </Button>
            </div>
          </Field>
          {add.isError && <Alert variant="destructive">{add.error.message}</Alert>}
        </form>
      )}
    </SwapFade>
  );
}

const unreachableHelp = (
  <>
    Set "Custom server access URLs" in the server's Plex network settings to <InlineCode>http://&lt;server-lan-ip&gt;:32400</InlineCode>, or add it by
    address.
  </>
);

function sameAddress(a: string, b: string) {
  return a.replace(/\/+$/, "") === b.replace(/\/+$/, "");
}

type ServerState = { kind: "selected"; mediaSourceId: number } | { kind: "pickable"; url: string } | { kind: "unreachable" };

function serverState(server: DiscoveredServer): ServerState {
  if (server.mediaSourceId !== null) return { kind: "selected", mediaSourceId: server.mediaSourceId };
  if (server.defaultUrl) return { kind: "pickable", url: server.defaultUrl };
  return { kind: "unreachable" };
}

function DiscoveredServers({
  servers,
  disabled,
  onAdd,
  onRemove,
}: {
  servers: ReturnType<typeof useDiscoveredServers>;
  disabled: boolean;
  onAdd: (url: string) => void;
  onRemove: (mediaSourceId: number) => void;
}) {
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between">
        <Text size="sm" tone="muted">
          Servers on your Plex account
        </Text>
        <Button type="button" variant="ghost" size="sm" disabled={servers.isFetching} onClick={() => void servers.refetch()}>
          {servers.isFetching ? "Scanning…" : "Rescan"}
        </Button>
      </div>
      <List>
        {servers.data?.map((server) => (
          <ServerOption key={server.id} server={server} disabled={disabled} onAdd={onAdd} onRemove={onRemove} />
        ))}
      </List>
    </div>
  );
}

function ServerOption({
  server,
  disabled,
  onAdd,
  onRemove,
}: {
  server: DiscoveredServer;
  disabled: boolean;
  onAdd: (url: string) => void;
  onRemove: (mediaSourceId: number) => void;
}) {
  const state = serverState(server);
  const selected = state.kind === "selected";
  const [showAddresses, setShowAddresses] = useState(false);
  const canChooseAddress = !selected && server.connections.some((connection) => connection.reachable);
  const pick = (checked: boolean) => {
    if (disabled) return;
    if (state.kind === "selected") onRemove(state.mediaSourceId);
    else if (state.kind === "pickable" && checked) onAdd(state.url);
  };
  return (
    <ListItem
      className="flex-wrap shadow-none data-[selected=true]:bg-transparent"
      selected={selected}
      selectLabel={server.name}
      onSelectedChange={state.kind === "unreachable" ? undefined : pick}
    >
      <ListItemBody>
        <span>
          {server.name}
          <Text as="span" size="sm" tone="muted">
            {" "}
            {server.owned ? "Owned" : "Shared"}
          </Text>
        </span>
        {selected && server.mediaSourceUrl && <span className="font-mono text-xs break-all">{server.mediaSourceUrl}</span>}
        {state.kind === "unreachable" && (
          <Tooltip content={unreachableHelp}>
            <span tabIndex={0}>Not reachable from here</span>
          </Tooltip>
        )}
      </ListItemBody>
      {canChooseAddress && (
        <ListItemTrailing>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="text-muted-foreground"
            aria-expanded={showAddresses}
            aria-label={`Choose address for ${server.name}`}
            onClick={() => setShowAddresses((v) => !v)}
          >
            Address
          </Button>
        </ListItemTrailing>
      )}
      {canChooseAddress && showAddresses && (
        <List className="basis-full">
          {server.connections.map((connection) => (
            <ConnectionOption
              key={connection.url}
              connection={connection}
              isDefault={connection.url === server.defaultUrl}
              disabled={disabled}
              onAdd={onAdd}
            />
          ))}
        </List>
      )}
    </ListItem>
  );
}

function ConnectionOption({
  connection,
  isDefault,
  disabled,
  onAdd,
}: {
  connection: ServerConnection;
  isDefault: boolean;
  disabled: boolean;
  onAdd: (url: string) => void;
}) {
  return (
    <ListItem className="flex-wrap">
      <ListItemBody>
        <span className="font-mono break-all">{connection.url}</span>
        <span>
          {connection.local ? "Local" : "Remote"}
          {isDefault && " · Default"}
          {!connection.reachable && " · Not reachable"}
        </span>
      </ListItemBody>
      <ListItemTrailing>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={disabled || !connection.reachable}
          onClick={() => onAdd(connection.url)}
        >
          Use
        </Button>
      </ListItemTrailing>
    </ListItem>
  );
}
