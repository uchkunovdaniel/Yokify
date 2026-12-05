<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import AuthShell from '#lib/components/auth-shell.svelte';
	import { login } from '#lib/auth.js';
	import { nextPath } from '#lib/auth-pages.js';

	let username = $state('');
	let password = $state('');
	let error = $state('');
	let busy = $state(false);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!username.trim() || !password) {
			error = 'Enter your username and password.';
			return;
		}
		busy = true;
		error = '';
		try {
			await login(fetch, username, password);
			await goto(nextPath(page.url), { invalidateAll: true, replaceState: true });
		} catch (err) {
			error = (err as Error).message;
			password = '';
		} finally {
			busy = false;
		}
	}
</script>

<AuthShell title="Sign in" description="Sign in to manage your functions.">
	<form onsubmit={submit} novalidate>
		<Field.Group>
			<Field.Field>
				<Field.Label for="username">Username</Field.Label>
				<Input
					id="username"
					bind:value={username}
					autocomplete="username"
					autocapitalize="none"
					spellcheck="false"
					required
				/>
			</Field.Field>
			<Field.Field>
				<Field.Label for="password">Password</Field.Label>
				<Input
					id="password"
					type="password"
					bind:value={password}
					autocomplete="current-password"
					required
				/>
			</Field.Field>
			{#if error}
				<p role="alert" class="text-sm text-destructive">{error}</p>
			{/if}
			<Button type="submit" class="w-full" disabled={busy}>
				{busy ? 'Signing in…' : 'Sign in'}
			</Button>
		</Field.Group>
	</form>
</AuthShell>
