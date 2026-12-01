export function PageHeader({ title, description }: { title: string; description: string }) {
  return (
    <header className="mb-8">
      <h1 className="text-2xl font-semibold">{title}</h1>
      <p className="mt-1 text-muted-foreground">{description}</p>
    </header>
  );
}
