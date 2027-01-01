export function tickOf(ids: string[], unticked: Set<string>) {
  const ticked = ids.filter((id) => !unticked.has(id)).length;
  if (ticked === 0) return false;
  return ticked === ids.length || "indeterminate";
}
