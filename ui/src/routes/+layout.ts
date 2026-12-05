import { redirect } from '@sveltejs/kit';
import { getAuth, type Auth } from '#lib/auth.js';
import { authPages, loginPath } from '#lib/auth-pages.js';

export const ssr = false;
export const prerender = false;

// Sends the browser to first-launch setup or to sign-in when it needs to be there.
export const load = async ({ fetch, url }) => {
	let auth: Auth;
	try {
		auth = await getAuth(fetch);
	} catch {
		return { auth: null }; // the server isn't running; the pages say so
	}
	const path = url.pathname;
	if (!auth.registered) {
		if (path !== '/setup') redirect(307, '/setup');
	} else if (!auth.username) {
		// load can't read the hash.
		if (path !== '/login')
			redirect(307, loginPath({ pathname: path, search: url.search, hash: '' }));
	} else if (authPages.includes(path)) {
		redirect(307, '/');
	}
	return { auth };
};
