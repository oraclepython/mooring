import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import RangeStrip from './RangeStrip.svelte';

it('/24: static .2-.19 is positioned from network+1', () => {
	render(RangeStrip, { network: '192.168.40.0/24', segments: [{ kind: 'static', label: 'Static', low: '192.168.40.2', high: '192.168.40.19' }] });
	const seg = screen.getByTitle('Static 192.168.40.2–192.168.40.19');
	expect(parseFloat(seg.style.left)).toBeCloseTo((1 / 254) * 100, 3);
	expect(parseFloat(seg.style.width)).toBeCloseTo((18 / 254) * 100, 3);
	expect(screen.getByText('192.168.40.1')).toBeInTheDocument();
	expect(screen.getByText('192.168.40.254')).toBeInTheDocument();
});

it('/23: size is 510', () => {
	render(RangeStrip, { network: '10.0.0.0/23', segments: [{ kind: 'pool', label: 'Pool', low: '10.0.0.2', high: '10.0.0.11' }] });
	const seg = screen.getByTitle('Pool 10.0.0.2–10.0.0.11');
	expect(parseFloat(seg.style.width)).toBeCloseTo((10 / 510) * 100, 3);
});

it('non-CIDR network: no bar', () => {
	render(RangeStrip, { network: '192.168.40.0', segments: [] });
	expect(screen.queryByTestId('strip-bar')).not.toBeInTheDocument();
});
