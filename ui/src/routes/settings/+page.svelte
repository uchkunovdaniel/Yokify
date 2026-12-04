<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Separator } from '#lib/components/ui/separator/index.js';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import PageHeader from '#lib/components/page-header.svelte';
	import ThemeSwitcher from '#lib/components/theme-switcher.svelte';
	import { page } from '$app/state';
	import { saveSettings, type Rollback } from '#lib/settings.js';
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';
	import { invalidateAll, replaceState } from '$app/navigation';
	import { disconnectGitHub, type GitHubState } from '#lib/github.js';

	// settings and error come from +page.ts (GET /api/settings).
	let { data } = $props();

	let engineChoice = $state('podman');

	let domain = $state('localhost');
	let autoStopDefault = $state(false);
	const github = $derived<GitHubState | null>(data.github);
	let disconnecting = $state(false);

	// The connect flow ends back here, saying how it went.
	$effect(() => {
		const done = page.url.searchParams.get('github');
		const problem = page.url.searchParams.get('github-error');
		if (!done && !problem) return;
		if (problem) toast.error("Couldn't connect GitHub", { description: problem });
		else toast('Connected GitHub');
		replaceState('/settings#git', {});
	});

	async function disconnect() {
		disconnecting = true;
		try {
			const left = await disconnectGitHub(fetch);
			toast('Disconnected GitHub', {
				description: 'Yōkify no longer reads your repositories. You can delete the app on GitHub.',
				action: left.appUrl
					? {
							label: 'Open GitHub',
							onClick: () => window.open(left.appUrl, '_blank', 'noopener,noreferrer')
						}
					: undefined
			});
			await invalidateAll();
		} catch (e) {
			toast.error((e as Error).message);
		} finally {
			disconnecting = false;
		}
	}

	const sections = ['Engine', 'Git', 'Defaults', 'Rollback', 'Users', 'Updates'];

	const rollbackChoices: { v: Rollback; t: string; d: string }[] = [
		{
			v: 'last',
			t: 'Only the last version',
			d: "Keeps the previous version's image and removes older ones after each deploy."
		},
		{
			v: 'every',
			t: 'Every deployment',
			d: "Keeps each deployment's image, so you can return to any of them. Uses more disk."
		}
	];
	let rollback = $derived(data.settings?.rollback);
	let savingRollback = $state(false);

	async function saveRollback(value: string) {
		const before = rollback;
		rollback = value as Rollback;
		savingRollback = true;
		try {
			await saveSettings(fetch, { rollback: value as Rollback });
			toast('Saved rollback setting', {
				description:
					value === 'last'
						? 'Older images are removed at the next deploy of each function.'
						: undefined
			});
		} catch (e) {
			rollback = before;
			toast.error((e as Error).message);
		} finally {
			savingRollback = false;
		}
	}

	const active = $derived(page.url.hash || `#${sections[0].toLowerCase()}`);
</script>

{#snippet disconnectDialog(description: string)}
	<AlertDialog.Root>
		<AlertDialog.Trigger>
			{#snippet child({ props })}
				<Button {...props} variant="outline" size="sm" disabled={disconnecting}>Disconnect</Button>
			{/snippet}
		</AlertDialog.Trigger>
		<AlertDialog.Content>
			<AlertDialog.Header>
				<AlertDialog.Title>Disconnect GitHub?</AlertDialog.Title>
				<AlertDialog.Description>{description}</AlertDialog.Description>
			</AlertDialog.Header>
			<AlertDialog.Footer>
				<AlertDialog.Cancel>Cancel</AlertDialog.Cancel>
				<AlertDialog.Action onclick={disconnect}>Disconnect</AlertDialog.Action>
			</AlertDialog.Footer>
		</AlertDialog.Content>
	</AlertDialog.Root>
{/snippet}

<PageHeader>
	{#snippet title()}
		<h1 class="type-heading">Settings</h1>
	{/snippet}
	{#snippet actions()}
		<ThemeSwitcher />
	{/snippet}
</PageHeader>

<div class="flex flex-wrap gap-8 p-6">
	<nav aria-label="Settings sections" class="flex w-40 flex-col gap-1">
		{#each sections as s (s)}
			{@const href = `#${s.toLowerCase()}`}
			<a
				{href}
				aria-current={href === active ? 'true' : undefined}
				class="rounded-md px-2 py-1.5 {href === active
					? 'bg-accent text-foreground'
					: 'text-muted-foreground hover:bg-accent hover:text-foreground'}"
			>
				{s}
			</a>
		{/each}
	</nav>

	<div class="flex max-w-2xl min-w-0 flex-1 flex-col gap-8">
		<section id="engine" class="flex flex-col gap-4">
			<div>
				<h2 class="type-heading">Container engine</h2>
				<p class="mt-1 text-muted-foreground">
					Builds and runs your functions. Changing it applies to the next deploy.
				</p>
			</div>
			<RadioGroup.Root bind:value={engineChoice} class="grid gap-3 sm:grid-cols-2">
				{#each [{ v: 'podman', t: 'Podman', d: 'Rootless, no background daemon.' }, { v: 'docker', t: 'Docker', d: 'Uses Docker Engine if it is installed.' }] as o (o.v)}
					<Label
						for="engine-{o.v}"
						class="flex cursor-pointer items-start gap-3 rounded-xl border p-4 has-[[data-state=checked]]:border-teal has-[[data-state=checked]]:bg-teal-tint"
					>
						<RadioGroup.Item value={o.v} id="engine-{o.v}" class="mt-0.5" />
						<span class="flex flex-col gap-1">
							<span class="flex items-center gap-2 font-medium">
								{o.t}
								{#if o.v === 'podman'}<Badge variant="secondary">Default</Badge>{/if}
							</span>
							<span class="font-normal text-muted-foreground">{o.d}</span>
						</span>
					</Label>
				{/each}
			</RadioGroup.Root>
			<div class="flex items-center justify-between gap-4">
				<span class="flex items-center gap-2 text-muted-foreground">
					<span class="size-1.5 rounded-full bg-ink-3"></span>
					Not connected
				</span>
				<Button
					variant="outline"
					onclick={() =>
						toast('Not connected yet', { description: 'The Yōkify server is not running.' })}
				>
					Test connection
				</Button>
			</div>
		</section>

		<Separator />

		<section id="git" class="flex flex-col gap-2">
			<h2 class="type-heading">Git accounts</h2>
			<p class="mb-2 text-muted-foreground">
				Connect an account to deploy its repositories and redeploy on every push.
			</p>
			<div class="flex flex-wrap items-center gap-3 border-t py-3">
				<div class="min-w-40 flex-1">
					<div class="font-medium">GitHub</div>
					<div class="type-label">
						{#if github?.connected}
							Connected as {github.account}
							{#if github.repositories !== undefined}
								· {github.repositories}
								{github.repositories === 1 ? 'repository' : 'repositories'}
							{/if}
						{:else if github?.installUrl}
							App created for {github.account}, not installed yet
						{:else if github}
							Not connected
						{:else}
							Can't read the GitHub connection
						{/if}
					</div>
					{#if github?.error}<div class="type-label text-destructive">{github.error}</div>{/if}
				</div>
				{#if github?.connected}
					<Button
						variant="outline"
						size="sm"
						href={github.manageUrl}
						target="_blank"
						rel="noreferrer"
					>
						Manage repository access
					</Button>
					{@render disconnectDialog(
						`Yōkify uninstalls its app from ${github.account} and stops reading your repositories. Functions already deployed keep running. The app itself stays on GitHub until you delete it there.`
					)}
				{:else if github?.installUrl}
					<Button variant="outline" size="sm" href={github.installUrl} data-sveltekit-reload>
						Finish installing
					</Button>
					{@render disconnectDialog(
						`Yōkify forgets the app it created for ${github.account}. The app itself stays on GitHub until you delete it there.`
					)}
				{:else if github}
					<Button variant="outline" size="sm" href="/api/github/connect" data-sveltekit-reload>
						Connect GitHub
					</Button>
				{/if}
			</div>
			{#each ['GitLab', 'Bitbucket'] as name (name)}
				<div class="flex flex-wrap items-center gap-3 border-t py-3">
					<div class="min-w-40 flex-1">
						<div class="font-medium">{name}</div>
						<div class="type-label">Coming later</div>
					</div>
					<Button variant="outline" size="sm" disabled>Connect {name}</Button>
				</div>
			{/each}
		</section>

		<Separator />

		<form
			id="defaults"
			class="flex flex-col gap-5"
			onsubmit={(e) => {
				e.preventDefault();
				toast('Saved defaults', { description: 'New functions use these settings.' });
			}}
		>
			<div>
				<h2 class="type-heading">Defaults for new functions</h2>
				<p class="mt-1 text-muted-foreground">
					Each function can change these in its own settings.
				</p>
			</div>
			<div class="flex max-w-sm flex-col gap-2">
				<Label for="domain">Base address</Label>
				<Input id="domain" class="type-mono" bind:value={domain} />
				<span class="type-label">
					Functions are reachable at <span class="type-mono">{domain}:PORT</span>.
				</span>
			</div>
			<div class="flex items-start justify-between gap-6">
				<div>
					<Label for="autostop-default">Stop idle functions</Label>
					<p class="mt-1 text-muted-foreground">
						Off by default. Saves memory on small machines; the first request after a stop waits for
						the start.
					</p>
				</div>
				<Switch id="autostop-default" bind:checked={autoStopDefault} />
			</div>
			<div><Button type="submit">Save</Button></div>
		</form>

		<Separator />

		<section id="rollback" class="flex flex-col gap-4">
			<div>
				<h2 class="type-heading">Rollback</h2>
				<p class="mt-1 text-muted-foreground">
					Which earlier versions of a function you can roll back to. Applies to every function.
				</p>
			</div>
			{#if rollback}
				<RadioGroup.Root
					value={rollback}
					onValueChange={saveRollback}
					disabled={savingRollback}
					class="grid gap-3 sm:grid-cols-2"
				>
					{#each rollbackChoices as o (o.v)}
						<Label
							for="rollback-{o.v}"
							class="flex cursor-pointer items-start gap-3 rounded-xl border p-4 has-[[data-state=checked]]:border-teal has-[[data-state=checked]]:bg-teal-tint"
						>
							<RadioGroup.Item value={o.v} id="rollback-{o.v}" class="mt-0.5" />
							<span class="flex flex-col gap-1">
								<span class="flex items-center gap-2 font-medium">
									{o.t}
									{#if o.v === 'last'}<Badge variant="secondary">Default</Badge>{/if}
								</span>
								<span class="font-normal text-muted-foreground">{o.d}</span>
							</span>
						</Label>
					{/each}
				</RadioGroup.Root>
			{:else}
				<p class="text-muted-foreground">Can't load the setting: {data.error}</p>
			{/if}
		</section>
	</div>
</div>
