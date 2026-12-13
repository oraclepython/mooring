import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import BlocksView from './BlocksView.svelte';

it('shows an if block with its expression, body and else', () => {
	render(BlocksView, {
		blocks: [
			{
				kind: 'if',
				expr_text: 'option vendor-class = "x"',
				body: [{ text: 'ignore client-updates;' }, { text: 'default-lease-time 60;' }],
				else: { body: [{ text: 'deny unknown-clients;' }] }
			}
		]
	});
	expect(screen.getByText('if')).toBeInTheDocument();
	expect(screen.getByText('option vendor-class = "x"')).toBeInTheDocument();
	expect(screen.getByText('ignore client-updates;')).toBeInTheDocument();
	expect(screen.getByText('default-lease-time 60;')).toBeInTheDocument();
	expect(screen.getByText('else')).toBeInTheDocument();
	expect(screen.getByText('deny unknown-clients;')).toBeInTheDocument();
});

it('shows an on block by its events and a define by its name', () => {
	render(BlocksView, { blocks: [{ kind: 'on', events: ['commit', 'release'], body: [{ text: 'log(info, "x");' }] }, { kind: 'define', name: 'f', body: [] }] });
	expect(screen.getByText('commit or release')).toBeInTheDocument();
	expect(screen.getByText('f')).toBeInTheDocument();
});

it('says so when there are no blocks', () => {
	render(BlocksView, { blocks: [] });
	expect(screen.getByText('No blocks.')).toBeInTheDocument();
	expect(screen.getByText('Blocks are edited through the API for now.')).toBeInTheDocument();
});
