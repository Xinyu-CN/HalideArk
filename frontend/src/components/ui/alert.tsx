import * as React from "react";
import { cn } from "@/lib/utils";

function Alert({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      role="alert"
      className={cn("flex items-start gap-2 rounded-md border bg-card px-3 py-2 text-sm text-card-foreground", className)}
      {...props}
    />
  );
}

export { Alert };
