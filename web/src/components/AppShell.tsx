import { useMutation } from "@tanstack/react-query";
import { Link, Outlet, useLocation } from "@tanstack/react-router";

import type { Me } from "@/api";
import { Brand } from "@/components/Brand";
import { Button, NavItem, Sidebar, SidebarBrand, SidebarFooter, SidebarNav } from "@reidmason/ui";

const navLinks = [
  { to: "/", label: "Overview", exact: true },
  { to: "/sync", label: "Sync" },
  { to: "/mappings", label: "Mappings" },
  { to: "/audit", label: "Audit log" },
  { to: "/media-sources", label: "Media sources" },
  { to: "/settings", label: "Settings" },
];

export function AppShell({ me }: { me: Me }) {
  const logout = useMutation({
    mutationFn: () => fetch("/auth/logout", { method: "POST" }),
    onSuccess: () => window.location.assign("/auth/login"),
  });

  const { pathname } = useLocation();

  return (
    <div className="flex min-h-screen flex-col md:flex-row">
      <Sidebar>
        <SidebarBrand>
          <Brand />
        </SidebarBrand>
        <SidebarNav aria-label="Main">
          {navLinks.map(({ to, label, exact }) => (
            <NavItem key={to} asChild active={exact ? pathname === to : pathname.startsWith(to)}>
              <Link to={to}>{label}</Link>
            </NavItem>
          ))}
        </SidebarNav>
        <SidebarFooter>
          <p className="truncate text-sm text-muted-foreground">
            Signed in as <span className="text-foreground">{me.displayName}</span>
          </p>
          <Button variant="outline" disabled={logout.isPending} onClick={() => logout.mutate()}>
            Sign out
          </Button>
          <p className="text-xs text-muted-foreground">{me.version}</p>
        </SidebarFooter>
      </Sidebar>
      <main className="min-w-0 flex-1 p-6 md:p-10">
        <div className="mx-auto max-w-3xl">
          <Outlet />
        </div>
      </main>
    </div>
  );
}
