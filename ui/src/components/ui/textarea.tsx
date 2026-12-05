import * as React from "react"
import { cn } from "cn"
import { describedBy, useFieldIds } from "@/components/ui/field-context"

// shadcn/ui's Textarea on the kit's field (assets/system.css .field textarea): a bare element inside
// a .field label; the kit gives it its height, radius, border and type.
function Textarea({ className, ...props }: React.ComponentProps<"textarea">) {
  const ids = useFieldIds()
  return (
    <textarea
      data-slot="textarea"
      className={cn(className)}
      {...props}
      aria-describedby={describedBy(ids, props["aria-describedby"])}
    />
  )
}

export { Textarea }
