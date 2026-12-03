import { render, screen } from '@testing-library/svelte';
import { test, expect } from 'vitest';
import FieldError from './FieldError.svelte';

test('a 422 with only findings lists each finding, not just the title', () => {
	render(FieldError, {
		problem: {
			status: 422,
			title: 'Unprocessable Entity',
			findings: [
				{ check: 'S-ddns-zone', subject: 'Global/Subnet(a)#0', message: 'no domain' },
				{ check: 'S-dup-mac', subject: 'Global/Host(b)#0', message: 'mac reused' }
			]
		},
		path: 'fixed_addresses'
	});
	expect(screen.getByText('S-ddns-zone · Global/Subnet(a)#0: no domain')).toBeTruthy();
	expect(screen.getByText('S-dup-mac · Global/Host(b)#0: mac reused')).toBeTruthy();
	expect(screen.queryByText('Unprocessable Entity')).toBeNull();
});

test('a 422 with only detail shows the detail', () => {
	render(FieldError, { problem: { status: 422, title: 'Unprocessable Entity', detail: 'refused because X' }, path: 'name' });
	expect(screen.getByText('refused because X')).toBeTruthy();
});

test('a title-only problem still shows the title', () => {
	render(FieldError, { problem: { status: 500, title: 'Boom' }, path: 'name' });
	expect(screen.getByText('Boom')).toBeTruthy();
});
