export type Status = 'Running' | 'Building' | 'Failed' | 'Stopped';

export type Source =
	| { kind: 'git'; provider: 'GitHub' | 'GitLab' | 'Bitbucket'; repo: string; branch: string }
	| { kind: 'folder'; path: string };

export interface Fn {
	name: string;
	status: Status;
	image: string;
	address: string | null;
	requests24h: number | null;
	lastDeploy: string;
	source: Source;
	runtime: string;
}

export interface Deployment {
	id: number;
	fn: string;
	source: string; // image, folder or git
	image: string;
	imageId: string; // the exact image, once a deploy succeeded
	trigger: 'manual' | 'push' | 'rollback';
	commit: string; // the full SHA, for Git deploys
	commitMessage: string; // its first line
	repo: string; // owner/name, for Git functions
	when: string;
	duration: string;
	result: 'Success' | 'Failed' | 'Building';
}

export type Level = 'info' | 'warn' | 'error';
export interface LogLine {
	t: string;
	level: Level;
	text: string;
}

export function sourceLabel(s: Source): string {
	return s.kind === 'git' ? `${s.provider} · ${s.repo} · ${s.branch}` : s.path;
}

/** Yōkipack's build settings. An empty field means "none". */
export type Plan = {
	Image: string;
	InstallFiles: string[] | null;
	Install: string;
	Build: string;
	Run: string;
};
