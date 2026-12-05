import * as React from "react"

// What a Field gives its control: the ids of its label, its hint and its error. A native input is
// named by its <label for>; a control that is not a native input (a switch is a button) names itself
// with the label's id, and a control points at its hint and error with aria-describedby.
//
// The context and its helpers live here, apart from field.tsx, so each component file exports
// components only: Fast Refresh reloads a module that does, and rebuilds the page for one that also
// exports a constant or a hook.
export type FieldIds = { labelId?: string; hintId?: string; errorId?: string }

export const FieldContext = React.createContext<FieldIds>({})

export function useFieldIds() {
  return React.useContext(FieldContext)
}

// describedBy joins the ids that describe a control, the ones it was given last
export function describedBy(ids: FieldIds, given?: string) {
  const list = [ids.hintId, ids.errorId, given].filter(Boolean)
  return list.length ? list.join(" ") : undefined
}
