type Fetch = typeof fetch;

export async function api<T = unknown>(f: Fetch, path: string, init?: RequestInit): Promise<T> {
	let res: Response;
	try {
		res = await f(`/api${path}`, init);
	} catch {
		throw new Error('The Yōkify server is not running.');
	}
	if (!res.ok) throw new Error((await res.text()).trim() || `The server answered ${res.status}.`);
	const text = await res.text();
	return (text ? JSON.parse(text) : null) as T;
}
