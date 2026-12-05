import { api } from '#lib/api.js';
import { streamBuild } from '#lib/folder.js';
import type { Plan } from '#lib/types.js';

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

/** One repository Yōkify can read, public or given to the GitHub App, as GET /api/github/repository sends it. */
export function getRepository(f: typeof fetch, repo: string) {
	return api<Repository>(f, `/github/repository?repo=${encodeURIComponent(repo)}`);
}

/**
 * owner/name from what someone types: owner/name, or a github.com link to the
 * repository or to a page in it. '' when it's neither.
 */
export function repoFromText(text: string): string {
	const m = text
		.trim()
		.match(
			/^(?:(?:https?:\/\/)?(?:www\.)?github\.com\/)?([A-Za-z0-9-]+)\/([A-Za-z0-9._-]+?)(?:\.git)?(?:[/?#].*)?$/
		);
	if (!m || m[2] === '.' || m[2] === '..') return '';
	return `${m[1]}/${m[2]}`;
}

/** The repository's branch names, in alphabetical order, as GET /api/github/branches sends them. */
export function getBranches(f: typeof fetch, repo: string) {
	return api<string[]>(f, `/github/branches?repo=${encodeURIComponent(repo)}`);
}

/** Deploys a branch's newest commit, passing each line of the build to onLog. Returns the new container's ID. */
export function deployRepository(
	f: typeof fetch,
	req: {
		repo: string;
		branch: string;
		name: string;
		port: number;
		plan?: Plan;
		env?: Record<string, string | null>;
		secrets?: string[];
	},
	onLog: (line: string) => void
) {
	return streamBuild(
		f,
		'/functions/git',
		{ method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(req) },
		onLog
	);
}

/** What Yōkipack makes of a branch's newest commit. */
export interface RepoDetection {
	containerfile: string;
	detected: boolean;
	plan: Plan;
	commit: string;
	commitMessage: string;
}

export function detectRepository(f: typeof fetch, repo: string, branch: string) {
	return api<RepoDetection>(f, '/github/detect', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ repo, branch })
	});
}
