import { StrictMode } from 'react'
import ReactDOM from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import App from './App'
import i18n, { i18nReady } from './i18n'
import { setRequestTimeoutMessageResolver } from './api'
import { normalizeAppLanguage } from './lib/i18nLanguages'
import { installRequestLanguage } from './lib/requestLanguage'
import './index.css'

const rootElement = document.getElementById('root')
const routerBasename = window.location.pathname.startsWith('/admin') ? '/admin' : undefined

setRequestTimeoutMessageResolver(() => i18n.t('common.requestTimeout'))
installRequestLanguage(() => normalizeAppLanguage(i18n.language))

if (!rootElement) {
  throw new Error('Root element #root not found')
}

async function bootstrap() {
  await i18nReady
  ReactDOM.createRoot(rootElement!).render(
    <StrictMode>
      <BrowserRouter basename={routerBasename}>
        <App />
      </BrowserRouter>
    </StrictMode>,
  )
}

void bootstrap()
