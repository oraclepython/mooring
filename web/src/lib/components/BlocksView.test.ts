import { render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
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
});

const NID = 'if=01a2421f-1f6d-7173-ac8f-e711a9bf8401';
const nested = { block: NID, kind: 'if' };
afterEach(() => vi.unstubAllGlobals());
const stub = (reply: () => Response) => vi.stubGlobal('fetch', async () => reply());
const inner = () => Response.json({ id: NID, kind: 'if', expr_text: 'option vendor-class-identifier = "x"', body: [{ text: 'default-lease-time 60;' }] });

it('a nested block is shown with its contents', async () => {
	stub(inner);
	render(BlocksView, { blocks: [{ kind: 'if', expr_text: 'known', body: [{ text: 'min-lease-time 60;' }, nested] }] });
	expect(await screen.findByText('default-lease-time 60;')).toBeInTheDocument();
	expect(screen.getByText('min-lease-time 60;')).toBeInTheDocument();
	expect(screen.getByText('option vendor-class-identifier = "x"')).toBeInTheDocument();
});

it('a nested block in an else branch is shown', async () => {
	stub(inner);
	render(BlocksView, { blocks: [{ kind: 'if', expr_text: 'known', body: [], else: { body: [nested] } }] });
	expect(await screen.findByText('default-lease-time 60;')).toBeInTheDocument();
});

it('a nested block that cannot be read says so', async () => {
	stub(() => Response.json({ status: 404, title: 'no such block' }, { status: 404 }));
	render(BlocksView, { blocks: [{ kind: 'if', expr_text: 'known', body: [nested] }] });
	expect(await screen.findByText(/no such block/)).toBeInTheDocument();
	expect(screen.getByText('Nested if block')).toBeInTheDocument();
});

it('keeps each statement on its own line and the space after a branch label', () => {
	const { container } = render(BlocksView, { blocks: [{ kind: 'switch', expr_text: 'x', cases: [{ value_text: '"port-1"', body: [{ text: 'a;' }, { text: 'break;' }] }] }] });
	// .body is the app layout's flex row (theme.css)
	expect(container.querySelector('.body')).toBeNull();
	expect(screen.getByText('case').parentElement).toHaveTextContent('case "port-1"');
});
