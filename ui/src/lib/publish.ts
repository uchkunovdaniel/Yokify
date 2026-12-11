import { api } from '#lib/api.js';

type Fetch = typeof fetch;

export type ProviderName = 'off' | 'domain' | 'cloudflare' | 'tailscale';

/** The saved Cloudflare settings. The token itself is never sent back. */
export interface CloudflareSettings {
	hasToken: boolean;
	accountId?: string;
	zoneId?: string;
	zone?: string;
}

/** A domain on Cloudflare that the token can see. */
export interface Zone {
	id: string;
	name: string;
	accountId: string;
}

export interface DomainSettings {
	domain: string;
	email?: string;
	httpPort?: number;
	httpsPort?: number;
}

export interface PublishStatus {
	state: 'off' | 'starting' | 'running' | 'error';
	error?: string;
}

/** How public links are served, as GET /api/publish says. */
export interface PublishSettings {
	provider: ProviderName;
	dashboardPublic: boolean;
	domain?: DomainSettings;
	cloudflare?: CloudflareSettings;
	tailscale?: { hasAuthKey: boolean }; // the key itself is never sent back
	status: PublishStatus;
	dashboardUrl?: string;
	dashboardError?: string;
	dashboardPending?: boolean;
}

export interface PublicState {
	public: boolean;
	publicUrl?: string;
	publicError?: string;
	publicPending?: boolean;
}

/** One of a function's own addresses, and its link or why it has none. */
export interface HostLink {
	host: string;
	url?: string;
	error?: string;
}

/** A function's own addresses, as PUT /api/functions/{name}/hostnames says. */
export interface HostnamesState {
	hostnames: string[];
	publicHosts?: HostLink[];
}

export function getPublish(f: Fetch) {
	return api<PublishSettings>(f, '/publish');
}

export function savePublish(
	f: Fetch,
	s: {
		provider: ProviderName;
		dashboardPublic: boolean;
		domain?: DomainSettings;
		cloudflare?: { token?: string; accountId: string; zoneId: string; zone: string };
		tailscale?: { authKey: string };
	}
) {
	return api<PublishSettings>(f, '/publish', {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(s)
	});
}

/** The domains a Cloudflare token can see; an empty token asks with the saved one. */
export function listZones(f: Fetch, token: string) {
	return api<Zone[]>(f, '/publish/cloudflare/zones', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ token })
	});
}

export function setPublic(f: Fetch, name: string, pub: boolean) {
	return api<PublicState>(f, `/functions/${encodeURIComponent(name)}/public`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ public: pub })
	});
}

export function setHostnames(f: Fetch, name: string, hostnames: string[]) {
	return api<HostnamesState>(f, `/functions/${encodeURIComponent(name)}/hostnames`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ hostnames })
	});
}

const label = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

/** Why a function can't have a public link under its name, or '' if it can. The server checks the same. */
export function publicNameProblem(name: string): string {
	if (name === 'yokify') return '“yokify” is kept for the dashboard’s link.';
	if (!label.test(name))
		return 'A public link needs a name of lowercase letters, digits and hyphens, at most 63 characters.';
	return '';
}

export function statusText(s: PublishStatus): string {
	switch (s.state) {
		case 'off':
			return 'Off. Functions have no public links.';
		case 'starting':
			return 'Starting…';
		case 'running':
			return 'Running';
		default:
			return `Error: ${s.error ?? 'unknown'}`;
	}
}
