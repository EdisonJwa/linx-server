import * as React from "react"
import { cn } from "cn"
import { FieldContext, type FieldIds } from "@/components/ui/field-context"

// shadcn/ui's shape on the kit's .field (assets/system.css): a label above its control, the hint
// under the control, and the reason in words when it fails.
// <Field label="Expiry" htmlFor="expiry"><select id="expiry" …/></Field>
function Field({
  className,
  label,
  hint,
  error,
  htmlFor,
  row = false,
  children,
  ...props
}: React.ComponentProps<"div"> & { label: React.ReactNode; hint?: React.ReactNode; error?: React.ReactNode; htmlFor?: string; row?: boolean }) {
  const ids: FieldIds = htmlFor
    ? { labelId: `${htmlFor}-label`, hintId: hint ? `${htmlFor}-hint` : undefined, errorId: error ? `${htmlFor}-error` : undefined }
    : {}
  return (
    <FieldContext.Provider value={ids}>
      <div data-slot="field" className={cn("field", row && "field--row", className)} {...props}>
        {label ? (
          <label id={ids.labelId} htmlFor={htmlFor}>
            {label}
          </label>
        ) : null}
        {children}
        {hint ? <span className="field__hint" id={ids.hintId}>{hint}</span> : null}
        {error ? <p className="field__error" id={ids.errorId} role="alert">{error}</p> : null}
      </div>
    </FieldContext.Provider>
  )
}

export { Field }
