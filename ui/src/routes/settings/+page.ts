import { api } from '#lib/api.js';
import { getGitHub, type GitHubState } from '#lib/github.js';
import type { Settings } from '#lib/settings.js';

export const load = async ({ fetch }) => {
	// The page still shows the other settings when GitHub can't be read.
	const github = getGitHub(fetch).catch((): GitHubState | null => null);
	try {
		return {
			settings: await api<Settings>(fetch, '/settings'),
			github: await github,
			error: null as string | null
		};
	} catch (e) {
		return { settings: null, github: await github, error: (e as Error).message };
	}
};
