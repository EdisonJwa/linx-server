import * as React from "react"
import { cn } from "cn"

// shadcn/ui's Progress as the native element (styles/components.css .progress): its own semantics and
// its indeterminate state come with it. <Progress value={42} label="Uploading notes.txt" />
function Progress({
  className,
  value,
  label,
  ...props
}: React.ComponentProps<"progress"> & { value?: number | null; label: string }) {
  return (
    <progress
      data-slot="progress"
      className={cn("progress", className)}
      aria-label={label}
      max={100}
      value={value == null ? undefined : Math.max(0, Math.min(100, value))}
      {...props}
    />
  )
}

export { Progress }
