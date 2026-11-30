import { api } from '#lib/api.js';
import { toRow, type Container } from '#lib/containers.js';

export const load = async ({ fetch, params, depends }) => {
	depends('app:containers');
	try {
		const list = (await api<Container[] | null>(fetch, '/containers')) ?? [];
		const c = list.find((c) => c.Names?.includes(params.name) || c.Id.startsWith(params.name));
		return { fn: c ? toRow(c) : null, error: null as string | null };
	} catch (e) {
		return { fn: null, error: (e as Error).message };
	}
};
