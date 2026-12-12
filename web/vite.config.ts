import { sveltekit } from '@sveltejs/kit/vite';
import adapter from '@sveltejs/adapter-static';
import { svelteTesting } from '@testing-library/svelte/vite';
import { defineConfig } from 'vitest/config';
import type { ProxyOptions } from 'vite';

// Dev server: /v1 and /api are proxied to a running mooring-api (see README.md).
const target = process.env.MOORING_DEV_API ?? 'https://127.0.0.1:18443';

const proxyOpts = (): ProxyOptions => ({
	target,
	secure: false,
	changeOrigin: true,
	configure: (proxy) => {
		proxy.on('proxyReq', (req) => req.setHeader('Origin', target));
	}
});

export default defineConfig({
	// SvelteKit 3 takes its configuration here; svelte.config.js is refused.
	plugins: [svelteTesting(), sveltekit({ adapter: adapter({ pages: 'build', assets: 'build', fallback: 'index.html' }) })],
	server: {
		proxy: { '/v1': proxyOpts(), '/api': proxyOpts() }
	},
	test: {
		environment: 'jsdom',
		include: ['src/**/*.test.ts'],
		setupFiles: ['src/test-setup.ts']
	}
});
