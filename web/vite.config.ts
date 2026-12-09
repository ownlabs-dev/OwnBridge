import formatjs from '@formatjs/unplugin/vite'
import react from '@vitejs/plugin-react'
import { writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { defineConfig } from 'vitest/config'

// The id of a text: a hash of the text and its description (the same pattern in package.json's i18n:extract).
const ID_PATTERN = '[sha512:contenthash:base64:6]'

const OUT_DIR = '../internal/webui/dist'

// The build empties the output directory; the repository keeps it with a .gitkeep (so the Go embed finds
// it before the first build), which is written again afterwards.
const keepOutDir = {
  name: 'keep-out-dir',
  apply: 'build' as const,
  closeBundle() {
    writeFileSync(resolve(import.meta.dirname, OUT_DIR, '.gitkeep'), '')
  },
}

export default defineConfig({
  plugins: [
    // Gives every text written with t(), FormattedMessage or defineMessage(s) its id, the same one
    // `npm run i18n:extract` writes to src/shared/i18n/lang/en.json (src/shared/i18n).
    formatjs({ idInterpolationPattern: ID_PATTERN, additionalFunctionNames: ['t'], flatten: false }),
    react(),
    keepOutDir,
  ],
  build: {
    outDir: OUT_DIR,
    emptyOutDir: true,
    rolldownOptions: {
      output: {
        // Libraries change less often than OwnBridge's own code; separate
        // files let the browser keep them cached across updates. Pages are
        // split off by the dynamic imports in each module's `page`.
        codeSplitting: {
          groups: [
            { name: 'react', test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/, priority: 2 },
            { name: 'query', test: /node_modules[\\/]@tanstack[\\/]/, priority: 2 },
            // Only the parts needed for the first screen; the rest travels with the pages.
            { name: 'ui-sdk', test: /node_modules[\\/]@ui-sdk[\\/]/, tags: ['$initial'], priority: 1 },
          ],
        },
      },
    },
  },
  server: {
    proxy: {
      // Keep the browser's Host header: the server may refuse changes whose
      // Origin names another host, and the string shorthand would rewrite
      // Host to 127.0.0.1:8080.
      '/api': { target: 'http://127.0.0.1:8080', changeOrigin: false },
    },
  },
  test: {
    environment: 'node',
  },
})
