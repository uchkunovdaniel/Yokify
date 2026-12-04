import { api } from '#lib/api.js';

/** Which deployments a function can be rolled back to. */
export type Rollback = 'every' | 'last';

/** Yōkify's own settings, as GET /api/settings sends them. */
export interface Settings {
	rollback: Rollback;
}

export async function saveSettings(f: typeof fetch, settings: Settings) {
	return api<Settings>(f, '/settings', {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(settings)
	});
}
