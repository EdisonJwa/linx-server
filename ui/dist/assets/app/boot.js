/* linx: the kit's two head lines (assets/starter.html), as an external file so the page keeps its
   Content-Security-Policy (script-src 'self': no inline script). It must stay a plain, blocking
   <script> in <head>, after the stylesheets and before the first paint.
   The hero's entrance guard (references/motion.md): html.m-enter makes the hero's words wait for
   motion.js instead of flashing; the 700ms mark fades them in if the app or motion.js is late.
   The moments' guard: mo-js, and mo-safe after 2.5s. */
document.documentElement.classList.add('m-enter');
setTimeout(() => document.documentElement.classList.add('m-enter-done'), 700);
document.documentElement.classList.add('mo-js');
setTimeout(() => document.documentElement.classList.add('mo-safe'), 2500);
