import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"
import { Slot } from "radix-ui"

// shadcn/ui's Button on the kit's one button pair (assets/system.css, .btn): the look is dealt for the
// page by <html data-buttons>, the height is the kit's control height. The ghost, danger and icon looks
// are the same rules on another ground (styles/components.css), so there is still one button.
const buttonVariants = cva("", {
  variants: {
    variant: {
      default: "btn btn--primary",
      secondary: "btn btn--secondary",
      outline: "btn btn--secondary",
      ghost: "btn btn--ghost",
      destructive: "btn btn--danger",
      link: "link",
    },
    size: {
      default: "",
      sm: "btn--sm",
      "icon-sm": "btn--sm btn--icon",
      icon: "btn--icon",
    },
  },
  defaultVariants: {
    variant: "default",
    size: "default",
  },
})

function Button({
  className,
  variant = "default",
  size = "default",
  asChild = false,
  ...props
}: React.ComponentProps<"button"> &
  VariantProps<typeof buttonVariants> & {
    asChild?: boolean
  }) {
  const Comp = asChild ? Slot.Root : "button"

  return (
    <Comp
      data-slot="button"
      data-variant={variant}
      data-size={size}
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  )
}

export { Button, buttonVariants }
