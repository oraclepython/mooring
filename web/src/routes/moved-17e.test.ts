import { expect, it } from 'vitest';
import { load as draftDiff } from './draft/diff/+page';
import { load as draftTest } from './draft/test/+page';
import { load as batch } from './batch/+page';
import { load as deploy } from './deploy/+page';
import { load as deployments } from './deployments/+page';
import { load as deploymentId } from './deployments/[id]/+page';
import { load as drift } from './drift/+page';
import { load as events } from './events/+page';
import { load as dns } from './dns/+page';
import { load as lifecycle } from './lifecycle/+page';
import { load as history } from './history/+page';
import { load as notifications } from './notifications/+page';
import { load as comments } from './comments/+page';

const go = (fn: (a: never) => unknown, arg: unknown) => {
	try {
		fn(arg as never);
	} catch (e) {
		const r = e as { status: number; location: string };
		return [r.status, r.location];
	}
	return null;
};
const u = (s: string) => new URL('http://x' + s);

it('old operations, monitoring and comments URLs redirect under their areas', () => {
	const cases: [(a: never) => unknown, string, string][] = [
		[draftDiff, '/draft/diff', '/operations/draft/diff'],
		[draftTest, '/draft/test', '/operations/draft/test'],
		[batch, '/batch', '/operations/batch'],
		[deploy, '/deploy', '/operations/deploy'],
		[deployments, '/deployments', '/operations/deployments'],
		[drift, '/drift', '/operations/drift'],
		[events, '/events', '/monitoring/events'],
		[dns, '/dns', '/monitoring/dns'],
		[lifecycle, '/lifecycle', '/monitoring/lifecycle'],
		[history, '/history', '/monitoring/history'],
		[notifications, '/notifications', '/monitoring/notifications'],
		[comments, '/comments', '/config/comments']
	];
	for (const [fn, from, to] of cases) expect(go(fn, { url: u(from) })).toEqual([307, to]);
	expect(go(batch, { url: u('/batch?x=1') })).toEqual([307, '/operations/batch?x=1']);
	expect(go(deploymentId, { params: { id: 'dep-1' }, url: u('/deployments/dep-1') })).toEqual([307, '/operations/deployments/dep-1']);
});
