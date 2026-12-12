import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// https://vite.dev/config/
export default defineConfig({
  base: '/overmind/',
  plugins: [react()],
  server: {
    proxy: {
      '/ws': {
        target: 'ws://localhost:8090',
        ws: true,
      },
      '/_shell': {
        target: 'http://localhost:8090',
      },
      '/overmind/api': {
        target: 'http://localhost:8090',
      },
      '/api': {
        target: 'http://localhost:8090',
      },
    },
  },
})
