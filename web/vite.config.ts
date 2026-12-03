import { sveltekit } from '@sveltejs/kit/vite';
import adapter from '@sveltejs/adapter-static';
import { svelteTesting } from '@testing-library/svelte/vite';
import { defineConfig } from 'vitest/config';

// Dev server: /v1 is proxied to a running mooring-api (see README.md).
const target = process.env.MOORING_DEV_API ?? 'https://127.0.0.1:18443';

export default defineConfig({
	// SvelteKit 3 takes its configuration here; svelte.config.js is refused.
	plugins: [svelteTesting(), sveltekit({ adapter: adapter({ pages: 'build', assets: 'build', fallback: 'index.html' }) })],
	server: {
		proxy: {
			'/v1': {
				target,
				secure: false,
				changeOrigin: true,
				configure: (proxy) => {
					proxy.on('proxyReq', (req) => req.setHeader('Origin', target));
				}
			}
		}
	},
	test: {
		environment: 'jsdom',
		include: ['src/**/*.test.ts'],
		setupFiles: ['src/test-setup.ts']
	}
});
