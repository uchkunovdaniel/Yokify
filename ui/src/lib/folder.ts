import { apiStream } from '#lib/api.js';

/** One line of the build route's streamed answer. */
type BuildEvent = { log?: string; id?: string; error?: string };

// Never worth uploading: dependencies are installed again by the build.
const skipped = /(^|\/)(node_modules|\.git)\//;

// Paths inside the picked folder: "my-app/src/a.js" becomes "src/a.js".
const inside = (f: File) => f.webkitRelativePath.slice(f.webkitRelativePath.indexOf('/') + 1);

/** The picked folder as form data, the way the server expects it. */
export function folderForm(files: File[]) {
	const body = new FormData();
	for (const f of files) {
		const path = inside(f);
		if (skipped.test(path)) continue;
		body.append('files', f);
		body.append('paths', path);
	}
	return body;
}

/** Calls a route that streams a build, passing each line of output to onLog. Returns the new container's ID. */
export async function streamBuild(
	f: typeof fetch,
	path: string,
	init: RequestInit,
	onLog: (line: string) => void
) {
	let id = '';
	await apiStream<BuildEvent>(f, path, init, (e) => {
		if (e.log !== undefined) onLog(e.log);
		if (e.error) throw new Error(e.error);
		if (e.id) id = e.id;
	});
	if (!id) throw new Error('The build stopped before it finished.');
	return id;
}

/** Sends a folder to the build route, passing each line of output to onLog. Returns the new container's ID. */
export function buildFolder(f: typeof fetch, body: FormData, onLog: (line: string) => void) {
	return streamBuild(f, '/containers/build', { method: 'POST', body }, onLog);
}
