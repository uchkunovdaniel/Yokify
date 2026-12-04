import { api } from '#lib/api.js';
import { logLines, toDeployment, type ApiDeployment } from '#lib/deployments.js';

export const load = async ({ fetch, params, depends }) => {
	depends('app:deployment');
	try {
		const d = await api<ApiDeployment>(fetch, `/deployments/${encodeURIComponent(params.id)}`);
		return { deployment: toDeployment(d), lines: logLines(d), error: null as string | null };
	} catch (e) {
		return { deployment: null, lines: [], error: (e as Error).message };
	}
};
