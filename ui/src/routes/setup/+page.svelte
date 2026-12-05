<script lang="ts">
	import { goto } from '$app/navigation';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import AuthShell from '#lib/components/auth-shell.svelte';
	import { register } from '#lib/auth.js';

	const minPassword = 8;

	let username = $state('');
	let password = $state('');
	let confirm = $state('');
	let error = $state('');
	let busy = $state(false);

	function problem() {
		if (!username.trim()) return 'Enter a username.';
		if ([...password].length < minPassword)
			return `The password needs at least ${minPassword} characters.`;
		if (password !== confirm) return "The passwords don't match.";
		return '';
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		error = problem();
		if (error) return;
		busy = true;
		try {
			await register(fetch, username.trim(), password);
			await goto('/', { invalidateAll: true });
		} catch (err) {
			error = (err as Error).message;
		} finally {
			busy = false;
		}
	}
</script>

<AuthShell
	title="Create your account"
	description="This is the only account on this Yōkify. You'll use it to sign in from now on."
>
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
					maxlength={64}
					required
				/>
			</Field.Field>
			<Field.Field>
				<Field.Label for="password">Password</Field.Label>
				<Input
					id="password"
					type="password"
					bind:value={password}
					autocomplete="new-password"
					maxlength={1024}
					required
				/>
				<Field.Description>At least {minPassword} characters.</Field.Description>
			</Field.Field>
			<Field.Field>
				<Field.Label for="confirm">Confirm password</Field.Label>
				<Input
					id="confirm"
					type="password"
					bind:value={confirm}
					autocomplete="new-password"
					maxlength={1024}
					required
				/>
			</Field.Field>
			{#if error}
				<p role="alert" class="text-sm text-destructive">{error}</p>
			{/if}
			<Button type="submit" class="w-full" disabled={busy}>
				{busy ? 'Creating account…' : 'Create account'}
			</Button>
		</Field.Group>
	</form>
</AuthShell>
