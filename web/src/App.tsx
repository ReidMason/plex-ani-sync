import { RouterProvider } from "@tanstack/react-router";

import { router } from "@/router";
import { Toaster, TooltipProvider } from "@reidmason/ui";

export function App() {
  return (
    <TooltipProvider>
      <RouterProvider router={router} />
      <Toaster />
    </TooltipProvider>
  );
}
