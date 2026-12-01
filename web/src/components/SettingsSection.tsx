import type { ReactNode } from "react";

export function SettingsSection({
  title,
  description,
  danger,
  children,
}: {
  title: string;
  description?: string;
  danger?: boolean;
  children: ReactNode;
}) {
  return (
    <section className="mt-10 first:mt-0">
      <h2 className={`border-b pb-2 text-lg font-semibold ${danger ? "border-destructive/40 text-destructive" : ""}`}>{title}</h2>
      {description && <p className="mt-3 text-sm text-muted-foreground">{description}</p>}
      <div className="mt-4">{children}</div>
    </section>
  );
}
