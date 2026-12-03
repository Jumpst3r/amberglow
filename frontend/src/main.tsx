import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import './styles/00-fonts.css'
import './index.css'
import App from './App.tsx'
import { startThemeColorSync } from './lib/themeColor'
import { installGlobalErrorReporting } from './lib/errorReporting'
import { startInstallCapture } from './lib/pwaInstall'

// Uncaught errors and unhandled rejections go to the backend log
// (POST /api/client-errors), next to the API records they came with.
installGlobalErrorReporting()

// The phone's status bar follows the theme the app resolved to, not the OS's.
startThemeColorSync()

// `beforeinstallprompt` fires once and early: hold it for the install banner.
startInstallCapture()

// Keeps hashed assets and the last app shell for a phone on a bad connection
// (public/sw.js). Production only: in dev it would cache Vite's modules.
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/sw.js').catch(() => {})
  })
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <BrowserRouter>
      <App />
    </BrowserRouter>
  </StrictMode>,
)
