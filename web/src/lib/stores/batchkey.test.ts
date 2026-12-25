import { beforeEach, expect, it } from 'vitest';
import { attemptDone, attemptKey, attemptOpen } from './batchkey';

const ops = [{ method: 'POST', path: '/v1/reservations', body: { name: 'a' } }] as const;
beforeEach(() => localStorage.clear());

it('asking whether an attempt is open creates none', () => {
	expect(attemptOpen('change-set', [...ops])).toBe(false);
	expect(localStorage.length).toBe(0);
});

it('an attempt is open for its own kind and queue until it is answered', () => {
	const key = attemptKey('change-set', [...ops]);
	expect(attemptOpen('change-set', [...ops])).toBe(true);
	expect(attemptOpen('batch', [...ops])).toBe(false);
	expect(attemptOpen('change-set', [...ops, ...ops])).toBe(false);
	expect(attemptKey('change-set', [...ops])).toBe(key);
	attemptDone('change-set');
	expect(attemptOpen('change-set', [...ops])).toBe(false);
});
