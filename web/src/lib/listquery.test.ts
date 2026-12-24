import { expect, it } from 'vitest';
import { exportHref, readQuery, writeQuery, listFrom } from './listquery';

it('reads filters with defaults', () => {
	expect(readQuery(new URL('http://x/a'), ['q', 'subnet'])).toEqual({ filters: {}, offset: 0, limit: 25 });
	expect(readQuery(new URL('http://x/a?q=foo&subnet=s1&other=1&offset=50&limit=100'), ['q', 'subnet'])).toEqual({ filters: { q: 'foo', subnet: 's1' }, offset: 50, limit: 100 });
});
it('ignores bad numbers', () => {
	expect(readQuery(new URL('http://x/a?offset=-3&limit=abc'), [])).toEqual({ filters: {}, offset: 0, limit: 25 });
	expect(readQuery(new URL('http://x/a?offset=1.5&limit=0'), [])).toEqual({ filters: {}, offset: 0, limit: 25 });
});
it('writes only what differs from the defaults', () => {
	expect(writeQuery({}, 0, 25)).toBe('');
	expect(writeQuery({ q: 'a b', subnet: '' }, 0, 25)).toBe('?q=a+b');
	expect(writeQuery({ q: 'x' }, 50, 100)).toBe('?q=x&offset=50&limit=100');
});

it('a limit above 500 is capped at 500', () => {
	expect(readQuery(new URL('http://x/a?limit=900'), []).limit).toBe(500);
});

it('a default limit of 100 applies when the URL has none', () => {
	expect(readQuery(new URL('http://x/a'), [], 100).limit).toBe(100);
	expect(readQuery(new URL('http://x/a?limit=50'), [], 100).limit).toBe(50);
});
it('writeQuery leaves out the limit equal to the given default', () => {
	expect(writeQuery({}, 0, 100, 100)).toBe('');
	expect(writeQuery({}, 0, 25, 100)).toBe('?limit=25');
});

it('exportHref: the caller format beats a filter named format', () => {
	expect(exportHref('subnets', 'csv', { format: 'conf', q: 'a' })).toBe('/api/v1/subnets/export?format=csv&q=a');
});

it('exportHref carries the format and the applied filters only', () => {
	expect(exportHref('subnets', 'csv', { q: '10.0' })).toBe('/api/v1/subnets/export?format=csv&q=10.0');
	expect(exportHref('subnets', 'conf', {})).toBe('/api/v1/subnets/export?format=conf');
});

const from = (v: string) => listFrom(new URL('http://x/a?from=' + encodeURIComponent(v)), ['q'], 25);

it('listFrom: no from is the plain list', () => {
	expect(listFrom(new URL('http://x/a'), ['q'], 25)).toBe('');
});
it('listFrom: the list query comes back', () => {
	expect(from('q=applied&offset=50&limit=50')).toBe('?q=applied&offset=50&limit=50');
});
it('listFrom: the default limit is left out', () => {
	expect(from('offset=25&limit=25')).toBe('?offset=25');
});
it('listFrom: never anything but known keys', () => {
	expect(from('//evil.test')).toBe('');
	expect(from('javascript:alert(1)')).toBe('');
	expect(from('offset=-5&limit=99999')).toBe('?limit=500');
	expect(from('q=' + 'a'.repeat(10000))).toBe('');
	expect(from('next=//evil.test&q=a')).toBe('?q=a');
});
