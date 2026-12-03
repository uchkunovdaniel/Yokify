import { api } from '#lib/api.js';
import { toDeployment, type ApiDeployment } from '#lib/deployments.js';

export const load = async ({ fetch }) => {
	try {
		const list = await api<ApiDeployment[]>(fetch, '/deployments');
		return { deployments: list.map(toDeployment), error: null as string | null };
	} catch (e) {
		return { deployments: [], error: (e as Error).message };
	}
};
