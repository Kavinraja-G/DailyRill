import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vitest/config';

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			compilerOptions: {
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			// embed.go puts this folder into the server binary.
			adapter: adapter({
				pages: 'dist/app',
				assets: 'dist/app',
				fallback: 'index.html',
				precompress: true
			})
		})
	],
	server: { proxy: { '/api': 'http://127.0.0.1:8080' } },
	test: { include: ['tests/**/*.test.ts'] }
});
