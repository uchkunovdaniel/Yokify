import { isNextVersion, toRow, type Container, type Row } from '#lib/containers.js';
import { savedAddresses } from '#lib/deployments.js';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch }) => {
	let rows: Row[] = [];
	let error: string | null = null;
	try {
		const [res, addresses] = await Promise.all([fetch('/api/containers'), savedAddresses(fetch)]);
		if (res.ok) {
			const list: Container[] | null = await res.json();
			rows = (list ?? [])
				.filter((c) => !isNextVersion(c, addresses))
				.map((c) => toRow(c, addresses.get(c.Names?.[0] ?? '')));
		} else {
			error = (await res.text()).trim() || `The server answered ${res.status}.`;
		}
	} catch {
		error = 'The Yōkify server is not running.';
	}
	return { rows, error };
};
