import * as React from "react"
import { cn } from "cn"
import { Switch as SwitchPrimitive } from "radix-ui"
import { describedBy, useFieldIds } from "@/components/ui/field-context"

// shadcn/ui's Switch on the kit's tokens (styles/components.css .switch): a checkbox's shape for on
// and off, 36 x 20, the action colour when on. It is a real button with role="switch", so inside a
// Field it is named by the field's label the way a native control is named by <label for>.
function Switch({ className, ...props }: React.ComponentProps<typeof SwitchPrimitive.Root>) {
  const ids = useFieldIds()
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      className={cn("switch", className)}
      {...props}
      aria-labelledby={props["aria-labelledby"] ?? ids.labelId}
      aria-describedby={describedBy(ids, props["aria-describedby"])}
    >
      <SwitchPrimitive.Thumb data-slot="switch-thumb" className="switch__thumb" />
    </SwitchPrimitive.Root>
  )
}

export { Switch }
