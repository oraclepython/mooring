// A deep $state proxy of a value, as a parent component would pass it, for tests.
export function reactive<T>(value: T): T {
	const s = $state(value);
	return s;
}
