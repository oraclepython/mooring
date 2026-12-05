<script lang="ts">
	// Display only: the bar from network+1 to broadcast-1 and each range as a translucent segment. Overlap judgement is the backend's.
	type Segment = { kind: 'static' | 'reservation' | 'pool'; label: string; low: string; high: string };
	let { network, segments }: { network: string; segments: Segment[] } = $props();

	const ip = (s: string): number | null => {
		const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s.trim());
		if (!m) return null;
		const o = m.slice(1).map(Number);
		if (o.some((x) => x > 255)) return null;
		return ((o[0] * 256 + o[1]) * 256 + o[2]) * 256 + o[3];
	};
	// CSP forbids style attributes: positions are set through the CSSOM.
	function place(el: HTMLElement, d: { left: number; width: number }) {
		const set = (v: { left: number; width: number }) => {
			el.style.left = `${v.left}%`;
			el.style.width = `${v.width}%`;
		};
		set(d);
		return { update: set };
	}
	const text = (n: number) => [n >>> 24, (n >>> 16) & 255, (n >>> 8) & 255, n & 255].join('.');

	const bar = $derived.by(() => {
		const m = /^([^/]+)\/(\d{1,2})$/.exec(network);
		if (!m) return null;
		const a = ip(m[1]);
		const p = Number(m[2]);
		if (a === null || p < 0 || p >= 31) return null;
		const hosts = 2 ** (32 - p);
		const net = a - (a % hosts);
		return { first: net + 1, last: net + hosts - 2, size: hosts - 2 };
	});
	const drawn = $derived.by(() => {
		if (!bar) return [];
		const out: { kind: Segment['kind']; title: string; left: number; width: number }[] = [];
		for (const s of segments) {
			const lo = ip(s.low);
			const hi = ip(s.high || s.low);
			if (lo === null || hi === null || hi < lo || hi < bar.first || lo > bar.last) continue;
			const l = Math.max(lo, bar.first);
			const h = Math.min(hi, bar.last);
			out.push({ kind: s.kind, title: `${s.label} ${s.low}–${s.high || s.low}`, left: ((l - bar.first) / bar.size) * 100, width: ((h - l + 1) / bar.size) * 100 });
		}
		return out;
	});
</script>

{#if bar}
	<div class="strip">
		<div class="ends mono"><span>{text(bar.first)}</span><span>{text(bar.last)}</span></div>
		<div class="bar" data-testid="strip-bar">
			{#each drawn as d}
				<div class="seg {d.kind}" title={d.title} use:place={d}></div>
			{/each}
		</div>
		<ul class="legend">
			<li><span class="sw static"></span> Static</li>
			<li><span class="sw reservation"></span> Reservation</li>
			<li><span class="sw pool"></span> Pool</li>
		</ul>
	</div>
{/if}

<style>
	.strip { --c-static: rgba(200, 120, 20, 0.55); --c-reservation: rgba(40, 120, 200, 0.55); --c-pool: rgba(40, 160, 80, 0.55); margin-top: 1rem; }
	.ends { display: flex; justify-content: space-between; font-size: 0.8em; }
	.bar { position: relative; height: 1.5rem; border: 1px solid currentColor; opacity: 1; }
	.seg { position: absolute; top: 0; bottom: 0; }
	.static, .sw.static { background: var(--c-static); }
	.reservation, .sw.reservation { background: var(--c-reservation); }
	.pool, .sw.pool { background: var(--c-pool); }
	.legend { display: flex; gap: 1rem; list-style: none; padding: 0; font-size: 0.8em; }
	.sw { display: inline-block; width: 0.9em; height: 0.9em; vertical-align: middle; }
</style>
