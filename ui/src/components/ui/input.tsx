import * as React from "react"
import { cn } from "cn"
import { describedBy, useFieldIds } from "@/components/ui/field-context"

// shadcn/ui's Input on the kit's field (assets/system.css .field input): the control height, radius,
// border and type come from the kit, so an input is a bare element inside a .field label.
function Input({ className, type, ...props }: React.ComponentProps<"input">) {
  const ids = useFieldIds()
  return (
    <input
      type={type}
      data-slot="input"
      className={cn(className)}
      {...props}
      aria-describedby={describedBy(ids, props["aria-describedby"])}
    />
  )
}

export { Input }
