import '@ui-sdk/core/web.css'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './app/App.tsx'
import './app/global.css'
import { I18nProvider } from './shared/i18n/index.ts'
import { QueryClientProvider, queryClient } from './shared/query/index.ts'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <I18nProvider>
        <App />
      </I18nProvider>
    </QueryClientProvider>
  </StrictMode>,
)
