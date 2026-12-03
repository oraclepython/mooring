import { render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import DraftBar from './DraftBar.svelte';
import { draft } from '../stores/draft';

it('shows counts and enables Deploy', () => {
	draft.set({ changes: 3, warnings: 2 });
	render(DraftBar);
	expect(screen.getByText('Draft: 3 changes · 2 warnings')).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Deploy' })).toBeEnabled();
	expect(screen.getByRole('button', { name: 'Diff' })).toBeEnabled();
});
it('no changes: Deploy and Test disabled', () => {
	draft.set({ changes: 0, warnings: 0 });
	render(DraftBar);
	expect(screen.getByText('No changes')).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Deploy' })).toBeDisabled();
	expect(screen.getByRole('button', { name: 'Test' })).toBeDisabled();
	expect(screen.getByRole('button', { name: 'Diff' })).toBeEnabled();
});
