import * as React from "react"
import { XIcon } from "lucide-react"
import { Button } from "@/components/ui/button"
import { cn } from "cn"
import { Slot } from "radix-ui"

// shadcn/ui's Dialog as the native <dialog> element (styles/components.css .dialog): the browser gives
// the top layer, an inert page behind it, Esc, and the focus back to the button that opened it, so the
// component adds no role, no focus trap and no key handler of its own.
//
//   <Dialog>
//     <DialogTrigger asChild><Button variant="destructive">Delete</Button></DialogTrigger>
//     <DialogContent>
//       <DialogHeader><DialogTitle>…</DialogTitle><DialogDescription>…</DialogDescription></DialogHeader>
//       <DialogFooter>
//         <DialogClose asChild><Button variant="secondary" autoFocus>Cancel</Button></DialogClose>
//         <Button variant="destructive">Delete</Button>
//       </DialogFooter>
//     </DialogContent>
//   </Dialog>
type DialogContextValue = { open: boolean; setOpen: (open: boolean) => void }

const DialogContext = React.createContext<DialogContextValue | null>(null)
function useDialog() {
  const ctx = React.useContext(DialogContext)
  if (!ctx) throw new Error("Dialog parts must sit inside <Dialog>")
  return ctx
}

function Dialog({
  open: controlledOpen,
  onOpenChange,
  defaultOpen = false,
  children,
}: {
  open?: boolean
  onOpenChange?: (open: boolean) => void
  defaultOpen?: boolean
  children: React.ReactNode
}) {
  const [uncontrolledOpen, setUncontrolledOpen] = React.useState(defaultOpen)
  const setOpen = React.useCallback(
    (next: boolean) => {
      setUncontrolledOpen(next)
      onOpenChange?.(next)
    },
    [onOpenChange],
  )
  const value = React.useMemo(() => ({ open: controlledOpen ?? uncontrolledOpen, setOpen }), [controlledOpen, uncontrolledOpen, setOpen])
  return <DialogContext.Provider value={value}>{children}</DialogContext.Provider>
}

function DialogTrigger({ asChild = false, type, ...props }: React.ComponentProps<"button"> & { asChild?: boolean }) {
  const { setOpen } = useDialog()
  const Comp = asChild ? Slot.Root : "button"
  // a dialog is often opened from inside a form: without a type, a plain button would submit it
  return <Comp data-slot="dialog-trigger" type={type ?? (asChild ? undefined : "button")} onClick={() => setOpen(true)} {...props} />
}

function DialogClose({ asChild = false, ...props }: React.ComponentProps<"button"> & { asChild?: boolean }) {
  const { setOpen } = useDialog()
  const Comp = asChild ? Slot.Root : "button"
  return <Comp data-slot="dialog-close" onClick={() => setOpen(false)} {...props} />
}

function DialogContent({ className, children, onClose, onClick, ...props }: React.ComponentProps<"dialog">) {
  const { open, setOpen } = useDialog()
  const ref = React.useRef<HTMLDialogElement | null>(null)
  React.useEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    if (open && !dialog.open) dialog.showModal()
    else if (!open && dialog.open) dialog.close()
  }, [open])
  return (
    <dialog
      data-slot="dialog-content"
      ref={ref}
      className={cn("dialog", className)}
      {...props}
      onClose={(event) => {
        // Esc, a form method="dialog", or a close() from elsewhere closes the native element first:
        // the caller's own work runs, and the React state follows so the dialog can open again.
        onClose?.(event)
        setOpen(false)
      }}
      onClick={(event) => {
        onClick?.(event)
        // a press on the backdrop lands on the dialog element itself, outside its panel
        if (event.target === event.currentTarget) setOpen(false)
      }}
    >
      <Button variant="ghost" size="icon-sm" className="dialog__close" aria-label="Close" onClick={() => setOpen(false)}>
        <XIcon aria-hidden="true" />
      </Button>
      <div className="dialog__body">{children}</div>
    </dialog>
  )
}

function DialogHeader({ className, ...props }: React.ComponentProps<"div">) {
  return <div data-slot="dialog-header" className={cn("grid gap-2", className)} {...props} />
}

function DialogFooter({ className, ...props }: React.ComponentProps<"div">) {
  return <div data-slot="dialog-footer" className={cn("btn-row", className)} {...props} />
}

function DialogTitle({ className, ...props }: React.ComponentProps<"h2">) {
  return <h2 data-slot="dialog-title" className={cn("t-h3", className)} {...props} />
}

function DialogDescription({ className, ...props }: React.ComponentProps<"p">) {
  return <p data-slot="dialog-description" className={cn("t-small muted", className)} {...props} />
}

export { Dialog, DialogTrigger, DialogClose, DialogContent, DialogHeader, DialogFooter, DialogTitle, DialogDescription }
