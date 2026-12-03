import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
import LoginForm from './LoginForm.svelte';

afterEach(() => {
	vi.restoreAllMocks();
	goto.mockReset();
});

async function login(status: number, next?: string) {
	const sent: string[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		sent.push(await req.text());
		return new Response(null, { status });
	});
	const ls = vi.spyOn(Storage.prototype, 'setItem');
	render(LoginForm, next ? { next } : {});
	await fireEvent.input(screen.getByLabelText('API token'), { target: { value: 'sekret' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Log in' }));
	return { sent, ls };
}

it('204 navigates to next; token sent, never stored', async () => {
	const { sent, ls } = await login(204, '/subnets');
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/subnets'));
	expect(JSON.parse(sent[0])).toEqual({ token: 'sekret' });
	expect(ls).not.toHaveBeenCalled();
	expect((screen.getByLabelText('API token') as HTMLInputElement).value).toBe('');
});
it('rejects an open-redirect next', async () => {
	await login(204, '//evil.example');
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/'));
});
it('401 shows Token not accepted', async () => {
	await login(401);
	expect(await screen.findByText('Token not accepted')).toBeInTheDocument();
	expect(goto).not.toHaveBeenCalled();
});
it('a network failure shows No answer from the API and clears the token', async () => {
	vi.stubGlobal('fetch', async () => {
		throw new TypeError('network');
	});
	render(LoginForm, {});
	await fireEvent.input(screen.getByLabelText('API token'), { target: { value: 'sekret' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Log in' }));
	expect(await screen.findByText('No answer from the API')).toBeInTheDocument();
	expect((screen.getByLabelText('API token') as HTMLInputElement).value).toBe('');
	expect(goto).not.toHaveBeenCalled();
});
