import { api } from '#lib/api.js';
import { ago } from '#lib/containers.js';
import type { Deployment, LogLine, Plan } from '#lib/types.js';
import type { HostLink } from '#lib/publish.js';

/** A deployment as GET /api/deployments sends it. */
export interface ApiDeployment {
	id: number;
	function: string;
	source: string;
	image: string;
	imageId?: string; // the exact image, once a deploy succeeded
	trigger?: 'manual' | 'push' | 'rollback'; // missing from servers before migration 007
	commit?: string;
	commitMessage?: string;
	repo?: string;
	startedAt: string; // ISO date
	finishedAt: string | null; // null while building
	result: 'building' | 'success' | 'failed';
	log?: string; // only from GET /api/deployments/{id}
}

const results = { building: 'Building', success: 'Success', failed: 'Failed' } as const;

function duration(start: string, end: string | null): string {
	if (!end) return '—';
	const s = Math.round((new Date(end).getTime() - new Date(start).getTime()) / 1000);
	return s < 60 ? `${s} s` : `${Math.floor(s / 60)} min ${s % 60} s`;
}

export function toDeployment(d: ApiDeployment): Deployment {
	return {
		id: d.id,
		fn: d.function,
		source: d.source,
		image: d.image,
		imageId: d.imageId ?? '',
		trigger: d.trigger ?? 'manual',
		commit: d.commit ?? '',
		commitMessage: d.commitMessage ?? '',
		repo: d.repo ?? '',
		when: ago(d.startedAt),
		duration: duration(d.startedAt, d.finishedAt),
		result: results[d.result]
	};
}

/** How a deployment started, for a list: "push" or "rollback", or its source when it was started by hand. */
export function origin(d: Deployment): string {
	return d.trigger === 'manual' ? d.source : d.trigger;
}

/** The deployment's commit on GitHub, or '' when it has none. */
export function commitUrl(d: Deployment): string {
	return d.repo && d.commit ? `https://github.com/${d.repo}/commit/${d.commit}` : '';
}

/** Splits a saved build log into lines for LogView. A failed build's last line is its error. */
export function logLines(d: ApiDeployment): LogLine[] {
	const lines = (d.log ?? '').split('\n');
	if (lines.at(-1) === '') lines.pop();
	return lines.map((text, i) => ({
		t: '',
		level: d.result === 'failed' && i === lines.length - 1 ? 'error' : 'info',
		text
	}));
}

/** A function as GET /api/functions/{name} sends it: where it came from and what its last deploy used. */
export interface SavedFunction {
	name: string;
	source: 'image' | 'folder' | 'git';
	settings: {
		image?: string;
		port?: number;
		plan?: Plan;
		address?: string;
		env?: Record<string, string>; // secret values come back empty
		secrets?: string[];
		repo?: string;
		branch?: string;
	};
	live?: number; // the deployment running now
	rollbackTo?: number[]; // the deployments Roll back can return to, newest first
	public?: boolean; // whether it has a public link
	publicUrl?: string; // the link, once the provider has one
	publicError?: string; // why a public function's link doesn't work
	publicPending?: boolean; // the link is on its way, such as a device still joining
	hostnames?: string[]; // its own addresses, such as shop.com
	publicHosts?: HostLink[]; // each own address's link or error, while public
	requests24h?: number | null; // its requests in the last 24 hours, null when they aren't counted
}

/** Every function Yōkify deployed, by name. The list still works without them. */
export async function savedFunctions(f: typeof fetch): Promise<Map<string, SavedFunction>> {
	try {
		const list = (await api<SavedFunction[] | null>(f, '/functions')) ?? [];
		return new Map(list.map((fn) => [fn.name, fn]));
	} catch {
		return new Map();
	}
}
