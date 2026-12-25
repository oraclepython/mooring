import type { components } from './api/schema';

type Item = components['schemas']['OperationItem'];

export const KIND_WORDS: Record<Item['kind'], string> = { batch: 'Batch', 'dns-records': 'DNS records', 'change-set': 'Change set', deployment: 'Deployment' };
export const STATUS_WORDS: Record<Item['status'], string> = { running: 'Running', done: 'Done', failed: 'Failed', cancelled: 'Cancelled', needs_attention: 'Needs attention' };
export const STATUS_TONES = { running: 'info', done: 'ok', failed: 'error', cancelled: 'neutral', needs_attention: 'warn' } as const;
/** The words of the DBOS panel: what kind of work, and how DBOS holds it. */
export const ENGINE_KIND_WORDS: Record<components['schemas']['EngineWorkflow']['kind'], string> = { ...KIND_WORDS, other: 'Other' };
export const ENGINE_STATUS_WORDS: Record<components['schemas']['EngineWorkflow']['status'], string> = { pending: 'Running', enqueued: 'Queued', delayed: 'Delayed', suspended: 'Suspended', recovery_used_up: 'Given up' };
/** The list filters of the Activity page, which the page of one operation keeps for the way back. */
export const LIST_FILTERS = ['kind', 'status'];
const options = (words: Record<string, string>) => Object.entries(words).map(([value, label]) => ({ value, label }));
export const KIND_OPTIONS = options(KIND_WORDS);
export const STATUS_OPTIONS = options(STATUS_WORDS);
