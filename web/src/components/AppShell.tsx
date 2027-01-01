import { useMutation } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";

import type { Me } from "@/api";
import { Brand } from "@/components/Brand";
import { buildVersion } from "@/buildVersion";
import { Banner, Button, NavItem, Sidebar, SidebarBrand, SidebarFooter, SidebarNav, Skeleton } from "@reidmason/ui";

const navLinks = [
  { to: "/", label: "Overview", exact: true },
  { to: "/sync", label: "Sync" },
  { to: "/mirror", label: "Mirror" },
  { to: "/backups", label: "Backups" },
  { to: "/mappings", label: "Mappings" },
  { to: "/audit", label: "Audit log" },
  { to: "/media-sources", label: "Media sources" },
  { to: "/settings", label: "Settings" },
];

export function AppShell({ me }: { me?: Me }) {
  const logout = useMutation({
    mutationFn: () => fetch("/auth/logout", { method: "POST" }),
    onSuccess: () => window.location.assign("/auth/login"),
  });

  return (
    <div className="flex min-h-screen flex-col md:flex-row">
      <Sidebar>
        <SidebarBrand>
          <Brand />
        </SidebarBrand>
        <SidebarNav aria-label="Main" className="order-last basis-full md:order-none md:basis-auto">
          {navLinks.map(({ to, label, exact }) => (
            <NavItem key={to} asChild>
              <Link to={to} activeOptions={{ exact }}>
                {label}
              </Link>
            </NavItem>
          ))}
        </SidebarNav>
        <SidebarFooter>
          <div className="truncate text-sm text-muted-foreground">
            Signed in as {me ? <span className="text-foreground">{me.displayName}</span> : <Skeleton className="inline-block h-4 w-20 align-middle" />}
          </div>
          <Button variant="outline" disabled={logout.isPending} onClick={() => logout.mutate()}>
            Sign out
          </Button>
          <div className="text-xs text-muted-foreground">{me ? me.version : <Skeleton className="h-4 w-12" />}</div>
        </SidebarFooter>
      </Sidebar>
      <main className="min-w-0 flex-1 p-6 md:p-10">
        <div className="mx-auto flex max-w-5xl flex-col gap-6">
          {me && me.version !== buildVersion && (
            <Banner action={<Button onClick={() => window.location.reload()}>Reload</Button>}>A new version is available.</Banner>
          )}
          {me && <Outlet />}
        </div>
      </main>
    </div>
  );
}
