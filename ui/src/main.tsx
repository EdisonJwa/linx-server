import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
// the deal's faces, self-hosted: the page's Content-Security-Policy allows no font host
import '@fontsource-variable/host-grotesk/wght.css'
import '@fontsource-variable/jetbrains-mono/wght.css'
import './index.css'
import { App } from './App'
import { readState, type AppState } from './lib/state'

const root = createRoot(document.getElementById('root')!)

// The server draws every page's shell and its state (a JSON block the shell carries). Without one (a
// lab or dev build) the sample state stands in; it is loaded only there, so no build the server
// serves carries it.
async function initialState(): Promise<AppState> {
  try {
    return readState()
  } catch (err) {
    if (import.meta.env.DEV || import.meta.env.VITE_LAB) return (await import('./dev/state')).devState()
    throw err
  }
}

initialState().then(
  (state) => root.render(<StrictMode><App state={state} /></StrictMode>),
  (err: unknown) => {
    console.error(err)
    root.unmount()
    document.getElementById('root')!.innerHTML =
      '<main class="tool"><div class="wrap narrow"><h1>The page did not load properly</h1>' +
      '<p>Reload it. If it stays like this, tell the person who runs this server.</p></div></main>'
  },
)
