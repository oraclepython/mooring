import { beforeEach, expect, it, vi } from 'vitest';
import { effectiveTheme, toggleTheme, initTheme } from './theme';

function osDark(dark: boolean) {
	vi.stubGlobal('matchMedia', (q: string) => ({ matches: dark && q.includes('dark'), media: q }));
}
beforeEach(() => {
	localStorage.clear();
	delete document.documentElement.dataset.theme;
});

it('toggle sets data-theme and localStorage', () => {
	osDark(false);
	expect(toggleTheme()).toBe('dark');
	expect(document.documentElement.dataset.theme).toBe('dark');
	expect(localStorage.getItem('mooring-theme')).toBe('dark');
	expect(toggleTheme()).toBe('light');
	expect(localStorage.getItem('mooring-theme')).toBe('light');
});
it('absent key follows prefers-color-scheme', () => {
	osDark(true);
	expect(effectiveTheme()).toBe('dark');
	osDark(false);
	expect(effectiveTheme()).toBe('light');
	initTheme();
	expect(document.documentElement.dataset.theme).toBeUndefined();
});
it('stored key wins', () => {
	osDark(true);
	localStorage.setItem('mooring-theme', 'light');
	initTheme();
	expect(document.documentElement.dataset.theme).toBe('light');
});
