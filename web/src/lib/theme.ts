export type Theme = 'light' | 'dark';
export const THEME_KEY = 'mooring-theme';

/** effectiveTheme: the stored choice, else the OS preference. */
export function effectiveTheme(): Theme {
	const stored = localStorage.getItem(THEME_KEY);
	if (stored === 'light' || stored === 'dark') return stored;
	return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

/** initTheme applies a stored choice; with none, CSS follows the OS. */
export function initTheme(): void {
	const stored = localStorage.getItem(THEME_KEY);
	if (stored === 'light' || stored === 'dark') document.documentElement.dataset.theme = stored;
}

export function toggleTheme(): Theme {
	const next: Theme = effectiveTheme() === 'dark' ? 'light' : 'dark';
	document.documentElement.dataset.theme = next;
	localStorage.setItem(THEME_KEY, next);
	return next;
}
