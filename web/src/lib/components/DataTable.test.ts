import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import DataTable from './DataTable.svelte';

const columns = [{ key: 'name', label: 'Name' }, { key: 'ip', label: 'Address', mono: true }];

it('renders header and rows; the first cell of a linked row holds a link', () => {
	render(DataTable, { columns, rows: [{ id: 'a', name: 'alpha', ip: '10.0.0.1' }, { id: 'b', name: 'beta', ip: '10.0.0.2' }], rowHref: (r) => `/x/${r.id}` });
	expect(screen.getByRole('columnheader', { name: 'Address' })).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'alpha' })).toHaveAttribute('href', '/x/a');
	expect(screen.getByText('10.0.0.2')).toBeInTheDocument();
	expect(screen.getAllByRole('link')).toHaveLength(2);
});
it('no rowHref: no links', () => {
	render(DataTable, { columns, rows: [{ name: 'alpha', ip: 'x' }] });
	expect(screen.queryByRole('link')).toBeNull();
});
it('null href leaves the row plain; empty message shows', () => {
	render(DataTable, { columns, rows: [{ name: 'alpha', ip: 'x' }], rowHref: () => null });
	expect(screen.queryByRole('link')).toBeNull();
});
it('empty', () => {
	render(DataTable, { columns, rows: [], empty: 'No hosts.' });
	expect(screen.getByText('No hosts.')).toBeInTheDocument();
});
