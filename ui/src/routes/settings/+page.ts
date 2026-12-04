import { api } from '#lib/api.js';
import type { Settings } from '#lib/settings.js';

export const load = async ({ fetch }) => {
	try {
		return { settings: await api<Settings>(fetch, '/settings'), error: null as string | null };
	} catch (e) {
		return { settings: null, error: (e as Error).message };
	}
};
