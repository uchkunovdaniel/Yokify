import { goto } from '$app/navigation';
import { api } from '#lib/api.js';

type Fetch = typeof fetch;

/** What GET /api/auth says: whether the account exists, and who is signed in. */
export interface Auth {
	registered: boolean;
	username?: string;
}

export function getAuth(f: Fetch) {
	return api<Auth>(f, '/auth');
}

function post(f: Fetch, path: string, username: string, password: string) {
	return api<Auth>(f, path, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ username, password })
	});
}

/** Creates the account on first launch and signs in. */
export function register(f: Fetch, username: string, password: string) {
	return post(f, '/auth/register', username, password);
}

export function login(f: Fetch, username: string, password: string) {
	return post(f, '/auth/login', username, password);
}

export function logout(f: Fetch) {
	return api<null>(f, '/auth/logout', { method: 'POST' });
}

/** Signs this browser out and shows the sign-in page. */
export async function signOut(f: Fetch) {
	await logout(f);
	await goto('/login', { invalidateAll: true });
}
