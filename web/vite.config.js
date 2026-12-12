import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ command }) => ({
  base: command === 'build' ? '/_curlz/' : '/',
  plugins: [react()],
  server: {
    proxy: {
      '/api/v1': 'http://localhost:3000',
      '/_curlz/config': 'http://localhost:3000',
    },
  },
}))
