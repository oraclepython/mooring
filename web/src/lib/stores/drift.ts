import { get, writable } from 'svelte/store';
import { api, type Problem } from '../api/client';
import type { components } from '../api/schema';
import { refreshDraft } from './draft';
import { loadMooring } from './mooring';
import { loadInstance } from './instance';
import { loadOperation, onDeployResult, onDeployStep, operation, type ResultEvent, type StepEvent } from './operations';
import { eventsDropped, onDhcpEvent, refetchEvents, reloadEvents, syncDdns, type DhcpEvent } from './events';

export type DriftState = {
	id: string;
	kind: 'clear' | 'reformatted' | 'unparseable' | 'drift';
	detected_at: string;
	summary?: string;
	parse_error?: string;
	draft_overlap?: { index: number; reason: string }[];
} | null;

export const drift = writable<DriftState>(null);

type DhcpdSchema = components['schemas']['Drift']['dhcpd'];
/** The generated shape; loaded_at and gate stay optional so an older answer still reads. */
export type DhcpdLoad = (Omit<DhcpdSchema, 'loaded_at' | 'gate'> & Partial<Pick<DhcpdSchema, 'loaded_at' | 'gate'>>) | null;
export const dhcpdLoad = writable<DhcpdLoad>(null);

/** The reason a closed gate gives, in words (the bands and the drift page share it). */
export const gateWords: Record<string, string> = {
	'dhcpd-died': 'dhcpd died',
	'dhcpd-config-error': 'dhcpd refused its configuration',
	'not-running': 'dhcpd is not running',
	'not-ready': 'dhcpd is running but has not reported ready',
	deploying: 'a deployment is running',
	restarting: 'dhcpd is being restarted',
	drift: 'dhcpd.conf was changed outside Mooring',
	'events-unavailable': "Mooring cannot see dhcpd's events",
	unknown: 'its state cannot be read'
};

/** The last restart's result; it outlives the band that started it until dismissed or the next attempt. */
export type RestartOutcome =
	| { kind: 'loaded' }
	| { kind: 'not_ready'; restarted_at?: string; problems: string[] }
	| { kind: 'error'; problem: Problem }
	| null;
export const lastRestart = writable<RestartOutcome>(null);

let es: EventSource | null = null;
const listeners = new Set<(s: DriftState) => void>();
const dnsListeners = new Set<() => void>();
const lifecycleListeners = new Set<() => void>();
export type OperationEvent = Pick<components['schemas']['OperationItem'], 'id' | 'kind' | 'status' | 'stage'>;
const operationListeners = new Set<(e: OperationEvent) => void>();
const stepListeners = new Set<(e: StepEvent) => void>();
const resultListeners = new Set<(e: ResultEvent) => void>();
export type LogLine = components['schemas']['LogLine'];
const logListeners = new Set<(l: LogLine) => void>();
// Seq of the newest log line seen (-1: not known yet). The stream can break (the browser aborts it when the
// host's network changes, as a dhcpd container restart does); lines logged meanwhile are read back on reopen.
let lastLogSeq = -1;

async function catchUpLog(): Promise<void> {
	try {
		const { data } = await api.GET('/v1/log', { params: { query: { limit: 200 } } });
		if (!data) return;
		const newest = data.lines.reduce((m, l) => Math.max(m, l.seq), 0);
		if (lastLogSeq >= 0 && newest > 0 && newest < lastLogSeq) {
			lastLogSeq = newest; // an older API instance: its numbers restart lower; deliver nothing
			return;
		}
		const fresh = [...data.lines].reverse().filter((l) => l.seq > lastLogSeq);
		const first = lastLogSeq < 0;
		for (const l of fresh) {
			lastLogSeq = Math.max(lastLogSeq, l.seq);
			if (!first) for (const f of logListeners) f(l);
		}
		if (first && lastLogSeq < 0) lastLogSeq = 0;
	} catch {
		// the next reopen tries again
	}
}
const notificationListeners = new Set<(n: components['schemas']['Notification']) => void>();

/** Numbers the reads and events of the drift state; an answer older than the latest is dropped. */
let driftSeq = 0;

/** refreshDrift reads GET /v1/drift once and sets the store. */
export async function refreshDrift(): Promise<void> {
	const mine = ++driftSeq;
	try {
		const { data } = await api.GET('/v1/drift');
		if (mine !== driftSeq || !data) return; // a newer read or event has the say
		drift.set((data.current as DriftState) ?? null);
		dhcpdLoad.set((data.dhcpd as DhcpdLoad) ?? null);
	} catch {
		// the stream's own band says when the connection is down; the next event or reopen reads again
	}
}

/** live is the state of the event stream as the user sees it: 'ok', 'retrying' (down for more than 10 s) or 'stopped' (gave up). */
export const live = writable<'ok' | 'retrying' | 'stopped'>('ok');
const RETRY_S = [5, 15, 30, 60, 120];
const SLOW_MS = 10_000;
const SETTLED_MS = 60_000;
let epoch = 0; // bumped by every start and stop: an answer to an older session check is ignored
let wanted = false; // connectDrift was called and not closed
let opener: (url: string) => EventSource = (u) => new EventSource(u);
let attempt = 0;
let openedAt = 0;
let retryTimer: ReturnType<typeof setTimeout> | null = null;
let slowTimer: ReturnType<typeof setTimeout> | null = null;

function clearTimers() {
	if (retryTimer) clearTimeout(retryTimer);
	if (slowTimer) clearTimeout(slowTimer);
	retryTimer = slowTimer = null;
}
function stop() {
	epoch++;
	wanted = false;
	attempt = 0;
	openedAt = 0;
	clearTimers();
	live.set('ok');
	globalThis.removeEventListener?.('online', reconnect);
}
// interrupted shows the band once the stream has been down for a while.
function interrupted() {
	if (slowTimer || get(live) !== 'ok') return;
	slowTimer = setTimeout(() => {
		slowTimer = null;
		live.set('retrying');
	}, SLOW_MS);
}
// retryLater reconnects the one event stream after a pause, a bounded number of times; this is a reconnect, not polling: it reads no data on a timer.
function retryLater() {
	if (!wanted || es || retryTimer) return;
	if (attempt >= RETRY_S.length) {
		clearTimers();
		live.set('stopped');
		return;
	}
	interrupted();
	retryTimer = setTimeout(() => {
		retryTimer = null;
		start();
	}, RETRY_S[attempt++] * 1000);
}
/** reconnect opens the stream now, with a fresh set of tries (the band's button, the browser's online event). */
export function reconnect(): void {
	if (!wanted || es) return;
	clearTimers();
	attempt = 0;
	if (get(live) !== 'ok') live.set('retrying'); // stopped no longer holds
	else interrupted(); // clearTimers dropped the pending band: count its 10 s again
	start();
}

function start(): void {
	if (es) return;
	epoch++;
	const src = opener('/api/v1/events');
	es = src;
	src.onopen = () => {
		clearTimers();
		openedAt = Date.now();
		live.set('ok');
		for (const f of openListeners) f();
		void refreshDraft(); // it may have moved while the stream was down
		void refreshDrift();
		void reloadEvents();
		void syncDdns();
		void catchUpLog();
		const op = get(operation);
		if (op && !op.result && (op.kind === 'deployment' || op.kind === 'restart')) void loadOperation(op.id, op.kind);
	};
	const parsed = <T>(e: Event): T | null => {
		try {
			return JSON.parse((e as MessageEvent).data) as T;
		} catch {
			return null;
		}
	};
	const drop = () => {
		src.close();
		if (es === src) {
			es = null;
		}
	};
	src.addEventListener('session-ended', (e) => {
		const ev = parsed<{ reason?: string }>(e);
		drop(); // no 3 s reconnect and no 401 round trip
		lastLogSeq = -1;
		stop();
		for (const f of sessionEndedListeners) f(ev?.reason ?? 'invalid');
	});
	src.onerror = () => {
		if (src.readyState !== 2) {
			interrupted(); // CONNECTING: the browser retries by itself
			return;
		}
		drop(); // CLOSED: the browser gave up (a non-200 answer)
		if (openedAt && Date.now() - openedAt >= SETTLED_MS) attempt = 0;
		openedAt = 0;
		interrupted();
		const mine = epoch;
		void api.GET('/v1/session').then(
			({ response }) => {
				if (mine !== epoch) return;
				if (response.status === 401) {
					stop();
					lastLogSeq = -1;
					for (const f of sessionEndedListeners) f('expired');
				} else retryLater();
			},
			() => {
				if (mine === epoch) retryLater(); // no answer: offline or the API is down
			}
		);
	};
	src.addEventListener('deploy-step', (e) => {
		const ev = parsed<Parameters<typeof onDeployStep>[0]>(e);
		if (!ev) return;
		onDeployStep(ev);
		for (const f of stepListeners) f(ev);
	});
	src.addEventListener('deploy-result', (e) => {
		const ev = parsed<Parameters<typeof onDeployResult>[0]>(e);
		if (!ev) return;
		onDeployResult(ev);
		for (const f of resultListeners) f(ev);
	});
	src.addEventListener('log-line', (e) => {
		const l = parsed<LogLine>(e);
		if (!l) return;
		if (l.seq <= lastLogSeq) return; // already delivered by the catch-up
		lastLogSeq = l.seq;
		for (const f of logListeners) f(l);
	});
	src.addEventListener('draft', () => void refreshDraft());
	src.addEventListener('instance', () => void loadInstance());
	src.addEventListener('drift', (e) => {
		let s: DriftState;
		try {
			s = JSON.parse((e as MessageEvent).data) as DriftState;
		} catch {
			return;
		}
		driftSeq++; // an older GET must not undo this event
		drift.set(s);
		for (const f of listeners) f(s);
		void refreshDrift();
	});
	src.addEventListener('dhcp-event', (e) => {
		let ev: DhcpEvent | undefined;
		try {
			ev = JSON.parse((e as MessageEvent).data) as DhcpEvent;
			onDhcpEvent(ev);
		} catch (err) {
			// the payload is never logged: only what failed and, when it parsed, which event
			console.warn('dhcp-event dropped', { error: err instanceof Error ? err.name : 'error', type: ev?.type, id: ev?.id });
			eventsDropped.update((n) => n + 1);
		}
	});
	// the server skipped some dhcp-event: this client was too slow
	src.addEventListener('dhcp-events-missed', () => {
		void refetchEvents();
		void syncDdns();
	});
	src.addEventListener('dns', () => {
		for (const f of dnsListeners) f();
	});
	src.addEventListener('operation', (e) => {
		const ev = parsed<OperationEvent>(e);
		if (ev) for (const f of operationListeners) f(ev);
	});
	const lifecycle = () => {
		for (const f of lifecycleListeners) f();
	};
	src.addEventListener('mooring-settings', () => void loadMooring());
	src.addEventListener('lifecycle', lifecycle);
	src.addEventListener('lifecycle-settings', lifecycle);
	src.addEventListener('notification', (e) => {
		let n: components['schemas']['Notification'];
		try {
			n = JSON.parse((e as MessageEvent).data);
		} catch {
			return;
		}
		for (const f of notificationListeners) f(n);
	});
	src.addEventListener('dhcpd', () => void refreshDrift());
	src.addEventListener('dhcpd-gate', () => void refreshDrift());
}

/** connect opens the one EventSource (idempotent); returns the close function. */
export function connectDrift(open: (url: string) => EventSource = (u) => new EventSource(u)): () => void {
	opener = open;
	if (!wanted) {
		wanted = true;
		globalThis.addEventListener?.('online', reconnect);
	}
	if (!es && !retryTimer) start();
	return () => {
		es?.close();
		es = null;
		lastLogSeq = -1;
		stop();
	};
}

/** onDrift registers a listener for every drift event; returns an unsubscribe. */
export function onDrift(f: (s: DriftState) => void): () => void {
	listeners.add(f);
	return () => listeners.delete(f);
}

/** onOperationEvent registers a listener for every `operation` event; returns an unsubscribe. */
export function onOperationEvent(f: (e: OperationEvent) => void): () => void {
	operationListeners.add(f);
	return () => operationListeners.delete(f);
}

/** onDeployStepEvent registers a listener for every `deploy-step` event, whatever console is open; returns an unsubscribe. */
export function onDeployStepEvent(f: (e: StepEvent) => void): () => void {
	stepListeners.add(f);
	return () => stepListeners.delete(f);
}

/** onDeployResultEvent registers a listener for every `deploy-result` event; returns an unsubscribe. */
export function onDeployResultEvent(f: (e: ResultEvent) => void): () => void {
	resultListeners.add(f);
	return () => resultListeners.delete(f);
}

/** onDns registers a listener for every dns event; returns an unsubscribe. */
export function onDns(f: () => void): () => void {
	dnsListeners.add(f);
	return () => dnsListeners.delete(f);
}

/** onLifecycle registers a listener for the lifecycle and lifecycle-settings events; returns an unsubscribe. */
export function onLifecycle(f: () => void): () => void {
	lifecycleListeners.add(f);
	return () => lifecycleListeners.delete(f);
}

const openListeners = new Set<() => void>();
const sessionEndedListeners = new Set<(reason: string) => void>();

/** onSessionEnded registers a listener for the end of the stream's session: 'logout' (logged out, in this tab or
 * another), 'invalid' (expired or token deleted, said by the server) or 'expired' (the stream was refused and
 * GET /v1/session answers 401); returns an unsubscribe. */
export function onSessionEnded(f: (reason: string) => void): () => void {
	sessionEndedListeners.add(f);
	return () => sessionEndedListeners.delete(f);
}

/** onOpen registers a listener for every SSE (re)connect; returns an unsubscribe. */
export function onOpen(f: () => void): () => void {
	openListeners.add(f);
	return () => openListeners.delete(f);
}

/** onNotification registers a listener for every notification event; returns an unsubscribe. */
export function onNotification(f: (n: components['schemas']['Notification']) => void): () => void {
	notificationListeners.add(f);
	return () => notificationListeners.delete(f);
}

/** onLogLine registers a listener for every log-line event; returns an unsubscribe. */
export function onLogLine(f: (l: LogLine) => void): () => void {
	logListeners.add(f);
	return () => logListeners.delete(f);
}
