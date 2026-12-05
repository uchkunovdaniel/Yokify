/** The pages shown without a session, and without the sidebar. */
export const authPages = ['/setup', '/login'];

/** The sign-in page, coming back to url afterwards. */
export function loginPath(url: { pathname: string; search: string; hash: string }) {
	const back = url.pathname + url.search + url.hash;
	return back === '/' ? '/login' : `/login?next=${encodeURIComponent(back)}`;
}

/** Where to go after signing in: the page asked for, if it is one of Yōkify's own. */
export function nextPath(url: { searchParams: { get(name: string): string | null } }) {
	const next = url.searchParams.get('next') ?? '';
	return /^\/(?![/\\])/.test(next) ? next : '/';
}
