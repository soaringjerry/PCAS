import { Navigate, Route, Routes } from 'react-router'
import { Shell } from './components/Shell'
import { HallPage } from './pages/HallPage'
import { InputsPage } from './pages/InputsPage'
import { FormerAbout, LibraryPage } from './pages/LibraryPage'
import { NotFound } from './pages/NotFound'
import { ObservePage } from './pages/ObservePage'
import { ObserveTracePage } from './pages/ObserveTracePage'
import { SettingsPage } from './pages/SettingsPage'
import { ThingPage } from './pages/ThingPage'

// Paths from earlier prototypes that now live on the home screen.
const retired = ['today', 'inbox', 'upcoming', 'ideas', 'things']

export function App() {
  return (
    <Routes>
      <Route element={<Shell />}>
        <Route index element={<HallPage />} />
        <Route path="t/:id" element={<ThingPage />} />
        <Route path="library" element={<LibraryPage />} />
        <Route path="inputs" element={<InputsPage />} />
        {/* The former page of its own; its links land on the same memories in the library. */}
        <Route path="about" element={<FormerAbout />} />
        <Route path="observe" element={<ObservePage />} />
        <Route path="observe/trace" element={<ObserveTracePage />} />
        <Route path="observe/trace/:usageId" element={<ObserveTracePage />} />
        <Route path="settings" element={<SettingsPage />} />
        {retired.map((p) => (
          <Route key={p} path={p} element={<Navigate to="/" replace />} />
        ))}
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  )
}
