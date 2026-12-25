import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import { problemOf } from '../api/client';
import ProblemList from './ProblemList.svelte';

it('a write refused while a deployment waits links to the question', () => {
	const body = { title: 'Conflict', operation: 'd1', errors: [{ path: '', code: 'deployment_unresolved', message: 'a deployment was interrupted' }] };
	render(ProblemList, { problem: problemOf(new Response(null, { status: 409 }), body) });
	expect(screen.getByRole('link', { name: 'Open the question' })).toHaveAttribute('href', '/operations/activity/d1');
});

it('another problem has no such link', () => {
	render(ProblemList, { problem: { status: 409, title: 'Conflict' } });
	expect(screen.queryByRole('link')).toBeNull();
});
