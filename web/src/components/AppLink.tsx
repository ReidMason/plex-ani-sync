import { type LinkProps, useLinkProps } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { TextLink } from "@reidmason/ui";

export function AppLink({ children, ...link }: LinkProps & { children: ReactNode }) {
  return <TextLink {...useLinkProps(link)}>{children}</TextLink>;
}
