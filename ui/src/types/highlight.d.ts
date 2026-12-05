// highlight.js gives "./lib/common" (the core and the ~40 common languages) no types of its own in its
// exports map; it is the same API as the root import, as a default export.
declare module "highlight.js/lib/common" {
  export { default } from "highlight.js"
  export * from "highlight.js"
}
