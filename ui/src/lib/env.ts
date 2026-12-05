/** One environment variable as the editors show it. */
export interface EnvRow {
	name: string;
	value: string;
	secret: boolean;
	saved?: boolean; // a saved secret whose value wasn't read: sent as null to keep it
	savedAs?: string; // the name it was saved under, which Show reads
}

export const envName = /^[A-Za-z_][A-Za-z0-9_]*$/;

/** The rows as the API takes them. Rows without a name are left out. */
export function toApiEnv(rows: EnvRow[]) {
	const env: Record<string, string | null> = {};
	const secrets: string[] = [];
	for (const r of rows) {
		const name = r.name.trim();
		if (!name) continue;
		env[name] = r.saved ? null : r.value;
		if (r.secret) secrets.push(name);
	}
	return { env, secrets };
}

/** The first problem with the rows, or '' when they can be saved. */
export function envProblem(rows: EnvRow[]): string {
	const seen = new Set<string>();
	for (const r of rows) {
		const name = r.name.trim();
		if (!name) continue;
		if (!envName.test(name)) return `${name} isn't a valid variable name`;
		if (seen.has(name)) return `${name} is there twice`;
		seen.add(name);
		// A saved value is only kept under its own name.
		if (r.saved && r.savedAs !== undefined && name !== r.savedAs)
			return `Enter a value for ${name}, or show the saved one first`;
	}
	return '';
}

/** Saved settings as rows. Secrets come with their value unread. */
export function fromSettings(env: Record<string, string> = {}, secrets: string[] = []): EnvRow[] {
	return Object.keys(env)
		.sort()
		.map((name) => {
			const secret = secrets.includes(name);
			return secret
				? { name, value: '', secret, saved: true, savedAs: name }
				: { name, value: env[name], secret };
		});
}
