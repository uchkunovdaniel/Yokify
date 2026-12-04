import { api } from '#lib/api.js';
import { streamBuild } from '#lib/folder.js';

/** The GitHub connection, as GET /api/github sends it. */
export interface GitHubState {
	connected: boolean; // the app exists and is installed
	account?: string; // the GitHub login that owns the app
	repositories?: number; // how many it can read
	installUrl?: string; // to finish installing it: a Yōkify route that goes on to GitHub
	manageUrl?: string; // to change which repositories it can read
	appUrl?: string; // where its owner can delete it
	error?: string; // why its repositories can't be counted
}

export function getGitHub(f: typeof fetch) {
	return api<GitHubState>(f, '/github');
}

/** Uninstalls the app and forgets it. The answer's appUrl is where to delete the app itself. */
export function disconnectGitHub(f: typeof fetch) {
	return api<GitHubState>(f, '/github', { method: 'DELETE' });
}

/** A repository the GitHub App can read, as GET /api/github/repositories sends it. */
export interface Repository {
	fullName: string; // owner/name
	defaultBranch: string;
	private: boolean;
}

export function getRepositories(f: typeof fetch) {
	return api<Repository[]>(f, '/github/repositories');
}

/** Deploys a branch's newest commit, passing each line of the build to onLog. Returns the new container's ID. */
export function deployRepository(
	f: typeof fetch,
	req: { repo: string; branch: string; name: string; port: number },
	onLog: (line: string) => void
) {
	return streamBuild(
		f,
		'/functions/git',
		{ method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(req) },
		onLog
	);
}
