import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import DeployResult from './DeployResult.svelte';

it('a drift refusal lists the differences', () => {
	render(DeployResult, {
		problem: {
			status: 409,
			title: 'The live file differs from the last deployment',
			errors: [{ code: 'drift', message: 'live file drifted' }],
			semantic_diff: [{ path: 'Global/Param(default-lease-time)#0', kind: 'changed', old: '600', new: '900' }]
		}
	});
	expect(screen.getByText(/Differences between the live file and the last deployment/)).toBeInTheDocument();
	expect(screen.getByText('path: Global/Param(default-lease-time)#0 · kind: changed · old: 600 · new: 900')).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Drift' })).toHaveAttribute('href', '/operations/drift');
});

it('a failed step shows title and step', () => {
	render(DeployResult, { problem: { status: 422, title: 'The deployment failed', step: 'test' } });
	expect(screen.getByText('The deployment failed')).toBeInTheDocument();
	expect(screen.getByText('Failed at step test')).toBeInTheDocument();
	expect(screen.queryByText(/Differences between/)).toBeNull();
});

it('a refusal or an end that waits for an answer links to the question', () => {
	render(DeployResult, { problem: { status: 409, title: 'deployment_unresolved', operation: 'd 1' } });
	expect(screen.getByRole('link', { name: 'Open the question' })).toHaveAttribute('href', '/operations/activity/d%201');
});
