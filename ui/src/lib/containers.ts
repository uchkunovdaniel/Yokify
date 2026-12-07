import type { SavedFunction } from '#lib/deployments.js';
import type { Fn, Status } from '#lib/types.js';

export type Row = Pick<
	Fn,
	'name' | 'status' | 'image' | 'address' | 'requests24h' | 'lastDeploy'
> & {
	id: string;
	publicUrl: string | null;
};

export interface Container {
	Id: string;
	Names: string[] | null;
	Image: string;
	State: string; // created, running, paused, exited, stopped, dead
	Created: string; // ISO date
	Ports: { host_ip: string; container_port: number; host_port: number; protocol: string }[] | null;
}

function toStatus(state: string): Status {
	if (state === 'running') return 'Running';
	if (state === 'dead') return 'Failed';
	return 'Stopped';
}

// browserAddress writes a listen address the way a browser opens it:
// ":8080", "0.0.0.0:8080" and "127.0.0.1:8080" all become "localhost:8080".
export function browserAddress(address: string): string {
	const i = address.lastIndexOf(':');
	const host = address.slice(0, i);
	const local = host === '' || host === '0.0.0.0' || host === '127.0.0.1';
	return (local ? 'localhost' : host) + address.slice(i);
}

export function ago(iso: string): string {
	const s = Math.round((Date.now() - new Date(iso).getTime()) / 1000);
	if (s < 60) return 'just now';
	if (s < 3600) return `${Math.floor(s / 60)} min ago`;
	if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
	return `${Math.floor(s / 86400)} d ago`;
}

/**
 * Whether c is the new version a blue-green deploy starts beside the old one:
 * for a few seconds it runs as "<function>-next". functions holds the names of
 * every function, so a function really named like that still shows.
 */
export function isNextVersion(c: Container, functions: Map<string, unknown>): boolean {
	const name = c.Names?.[0] ?? '';
	const base = name.slice(0, -'-next'.length);
	return name.endsWith('-next') && !functions.has(name) && functions.has(base);
}

// saved is the function as Yōkify recorded it, when Yōkify deployed it: its
// address and request count. Without an address, the function is reached on
// the container's own published port.
export function toRow(c: Container, saved?: SavedFunction | null): Row {
	const address = saved?.settings.address;
	const port = c.Ports?.find((p) => p.host_port > 0);
	const own = port ? `localhost:${port.host_port}` : null;
	return {
		name: c.Names?.[0] ?? c.Id.slice(0, 12),
		status: toStatus(c.State),
		image: c.Image,
		address: c.State === 'running' ? (address ? browserAddress(address) : own) : null,
		requests24h: saved?.requests24h ?? null,
		publicUrl: saved?.publicUrl ?? null,
		lastDeploy: ago(c.Created),
		id: c.Id
	};
}
