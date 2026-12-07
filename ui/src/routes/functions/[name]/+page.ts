import { api } from '#lib/api.js';
import { toRow, type Container } from '#lib/containers.js';
import { getPublish, type PublishSettings } from '#lib/publish.js';
import { toDeployment, type ApiDeployment, type SavedFunction } from '#lib/deployments.js';

export const load = async ({ fetch, params, depends }) => {
	depends('app:containers');
	try {
		const publish = getPublish(fetch).catch((): PublishSettings | null => null);
		const list = (await api<Container[] | null>(fetch, '/containers')) ?? [];
		const c = list.find((c) => c.Names?.includes(params.name) || c.Id.startsWith(params.name));
		const name = c ? toRow(c).name : null;
		const last = name ? await saved(fetch, name) : null;
		const fn = c ? toRow(c, last) : null;
		return {
			fn,
			history: name ? await history(fetch, name) : [],
			saved: last,
			publish: await publish,
			error: null as string | null
		};
	} catch (e) {
		return { fn: null, history: [], saved: null, publish: null, error: (e as Error).message };
	}
};

// The function's deployments, newest first. The page still works without them.
async function history(f: typeof fetch, name: string) {
	try {
		const list = await api<ApiDeployment[]>(f, `/deployments?function=${encodeURIComponent(name)}`);
		return list.map(toDeployment);
	} catch {
		return [];
	}
}

// How the function was last deployed, so Deploy can do it again. null when
// Yōkify has no record of it, such as a container made outside Yōkify.
async function saved(f: typeof fetch, name: string) {
	try {
		return await api<SavedFunction>(f, `/functions/${encodeURIComponent(name)}`);
	} catch {
		return null;
	}
}
