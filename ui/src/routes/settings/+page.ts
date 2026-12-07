import { api } from '#lib/api.js';
import { getGitHub, type GitHubState } from '#lib/github.js';
import { getPublish, type PublishSettings } from '#lib/publish.js';
import type { Settings } from '#lib/settings.js';

export const load = async ({ fetch }) => {
	// The page still shows the other settings when GitHub or public links can't be read.
	const github = getGitHub(fetch).catch((): GitHubState | null => null);
	const publish = getPublish(fetch).catch((): PublishSettings | null => null);
	try {
		return {
			settings: await api<Settings>(fetch, '/settings'),
			github: await github,
			publish: await publish,
			error: null as string | null
		};
	} catch (e) {
		return {
			settings: null,
			github: await github,
			publish: await publish,
			error: (e as Error).message
		};
	}
};
