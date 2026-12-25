// Filter inputs that follow the address (pages kept in the address, see paged.svelte.ts).
import { untrack } from 'svelte';

/**
 * followed keeps local input state for the filters of the address. A value of
 * the address is copied into its input only when it differs from the last one
 * the page applied itself, so an answer to the page's own change never
 * overwrites what is being typed, and Back still restores the inputs.
 */
export function followed<T extends Record<string, string | boolean>>(address: () => T) {
	const applied: T = { ...untrack(address) };
	const inputs: T = $state({ ...applied });
	$effect(() => {
		const a = address();
		untrack(() => {
			for (const k in a) if (a[k] !== applied[k]) applied[k] = inputs[k] = a[k];
		});
	});
	return {
		inputs,
		applied: applied as Readonly<T>,
		/** what the page is about to write into the address */
		apply: (values: Partial<T>) => void Object.assign(applied, values)
	};
}
