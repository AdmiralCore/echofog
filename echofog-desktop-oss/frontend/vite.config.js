import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import path from 'path';
import { cspPlugin } from './csp.mjs';

export default defineConfig({
  plugins: [svelte(), cspPlugin()],
  resolve: {
    alias: {
      '@wailsjs': path.resolve(__dirname, './wailsjs'),
    },
  },
});
