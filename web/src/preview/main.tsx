import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router'
import { App } from '@/App'
import '@/index.css'
import { installFakeBackend, THREAD_ID } from './fake'
import { states } from './states'

// ?state=<name>&theme=dark|light. Without a state, an index of them all.
const params = new URLSearchParams(location.search)
const state = states.find((s) => s.name === params.get('state'))
const dark = (params.get('theme') ?? 'dark') === 'dark'
document.documentElement.classList.toggle('dark', dark)

const root = createRoot(document.getElementById('root')!)
if (state) {
  installFakeBackend(state)
  root.render(
    <StrictMode>
      <MemoryRouter initialEntries={[`/t/${THREAD_ID}`]}>
        <App />
      </MemoryRouter>
    </StrictMode>,
  )
} else {
  root.render(
    <main className="mx-auto max-w-xl p-6 font-sans">
      <h1 className="mb-4 text-lg font-semibold">UI preview states</h1>
      <ul className="space-y-2">
        {states.map((s) => (
          <li key={s.name}>
            <a className="underline" href={`?state=${s.name}`}>
              {s.name}
            </a>
            <span className="text-muted-foreground"> {s.description}</span>
          </li>
        ))}
      </ul>
    </main>,
  )
}
