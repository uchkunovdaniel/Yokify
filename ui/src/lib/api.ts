type Fetch = typeof fetch;

async function request(f: Fetch, path: string, init?: RequestInit): Promise<Response> {
	let res: Response;
	try {
		res = await f(`/api${path}`, init);
	} catch {
		throw new Error('The Yōkify server is not running.');
	}
	if (!res.ok) throw new Error((await res.text()).trim() || `The server answered ${res.status}.`);
	return res;
}

export async function api<T = unknown>(f: Fetch, path: string, init?: RequestInit): Promise<T> {
	const text = await (await request(f, path, init)).text();
	return (text ? JSON.parse(text) : null) as T;
}

/** Calls an API route that streams its answer, one JSON value per line, as it arrives. */
export async function apiStream<T>(
	f: Fetch,
	path: string,
	init: RequestInit,
	onValue: (value: T) => void
): Promise<void> {
	const res = await request(f, path, init);
	if (!res.body) throw new Error('The server sent an empty answer.');
	const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
	let rest = '';
	for (;;) {
		const { value, done } = await reader.read();
		if (done) break;
		const lines = (rest + value).split('\n');
		rest = lines.pop() ?? '';
		for (const line of lines) if (line) onValue(JSON.parse(line) as T);
	}
	if (rest) onValue(JSON.parse(rest) as T);
}
