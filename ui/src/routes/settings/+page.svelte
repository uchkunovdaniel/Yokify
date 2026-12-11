<script lang="ts">
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Separator } from '#lib/components/ui/separator/index.js';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import PageHeader from '#lib/components/page-header.svelte';
	import ThemeSwitcher from '#lib/components/theme-switcher.svelte';
	import { page } from '$app/state';
	import { saveSettings, type Rollback } from '#lib/settings.js';
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';
	import { invalidateAll, replaceState } from '$app/navigation';
	import { disconnectGitHub, type GitHubState } from '#lib/github.js';
	import { signOut } from '#lib/auth.js';
	import {
		getPublish,
		listZones,
		savePublish,
		statusText,
		type ProviderName,
		type PublishStatus,
		type Zone
	} from '#lib/publish.js';

	// settings and error come from +page.ts (GET /api/settings).
	let { data } = $props();

	const username = $derived<string>(page.data.auth?.username ?? '');
	let signingOut = $state(false);

	async function leave() {
		signingOut = true;
		try {
			await signOut(fetch);
		} catch (e) {
			toast.error((e as Error).message);
			signingOut = false;
		}
	}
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

	const sections = ['Account', 'Git', 'Public', 'Rollback'];

	// Public links. The form starts from what's saved and is the user's after that.
	const savedPublish = untrack(() => data.publish);
	let provider = $state<ProviderName>(savedPublish?.provider ?? 'off');
	let pubDomain = $state(savedPublish?.domain?.domain ?? '');
	let pubEmail = $state(savedPublish?.domain?.email ?? '');
	let httpPort = $state(savedPublish?.domain?.httpPort ?? 80);
	let httpsPort = $state(savedPublish?.domain?.httpsPort ?? 443);
	let dashboardPublic = $state(savedPublish?.dashboardPublic ?? false);
	let pubStatus = $state<PublishStatus | null>(savedPublish?.status ?? null);
	let dashboardUrl = $state(savedPublish?.dashboardUrl ?? '');
	let dashboardError = $state(savedPublish?.dashboardError ?? '');
	let dashboardPending = $state(savedPublish?.dashboardPending ?? false);
	let authKey = $state(''); // only ever typed in; the saved key never comes back
	let hasAuthKey = $state(savedPublish?.tailscale?.hasAuthKey ?? false);
	let cfToken = $state(''); // only ever typed in; the saved token never comes back
	let cfHasToken = $state(savedPublish?.cloudflare?.hasToken ?? false);
	const savedZone = savedPublish?.cloudflare;
	let zones = $state<Zone[]>(
		savedZone?.zoneId
			? [{ id: savedZone.zoneId, name: savedZone.zone ?? '', accountId: savedZone.accountId ?? '' }]
			: []
	);
	let zoneId = $state(savedZone?.zoneId ?? '');
	let findingZones = $state(false);
	const zone = $derived(zones.find((z) => z.id === zoneId));

	async function findZones() {
		findingZones = true;
		publishProblem = '';
		try {
			zones = await listZones(fetch, cfToken);
			if (!zones.some((z) => z.id === zoneId)) zoneId = zones[0]?.id ?? '';
			if (!zones.length)
				publishProblem = 'The token sees no domains. Give it Zone · Zone · Read for your domain.';
		} catch (err) {
			publishProblem = (err as Error).message;
		} finally {
			findingZones = false;
		}
	}
	let savingPublish = $state(false);
	let publishProblem = $state('');

	function showPublish(p: {
		status: PublishStatus;
		dashboardUrl?: string;
		dashboardError?: string;
		dashboardPending?: boolean;
		tailscale?: { hasAuthKey: boolean };
		cloudflare?: { hasToken: boolean };
	}) {
		pubStatus = p.status;
		dashboardUrl = p.dashboardUrl ?? '';
		dashboardError = p.dashboardError ?? '';
		dashboardPending = p.dashboardPending ?? false;
		hasAuthKey = p.tailscale?.hasAuthKey ?? false;
		cfHasToken = p.cloudflare?.hasToken ?? false;
	}

	// While the provider starts, or the dashboard's link is on its way, ask
	// how it's doing every second and a half.
	$effect(() => {
		if (pubStatus?.state !== 'starting' && !dashboardPending) return;
		const timer = setInterval(async () => {
			try {
				showPublish(await getPublish(fetch));
			} catch {
				// The next tick tries again.
			}
		}, 1500);
		return () => clearInterval(timer);
	});

	async function savePublic(e: SubmitEvent) {
		e.preventDefault();
		savingPublish = true;
		publishProblem = '';
		try {
			showPublish(
				await savePublish(fetch, {
					provider,
					dashboardPublic,
					domain:
						provider === 'domain'
							? {
									domain: pubDomain,
									email: pubEmail,
									httpPort: Number(httpPort),
									httpsPort: Number(httpsPort)
								}
							: undefined,
					cloudflare:
						provider === 'cloudflare'
							? {
									token: cfToken || undefined,
									accountId: zone?.accountId ?? '',
									zoneId: zone?.id ?? '',
									zone: zone?.name ?? ''
								}
							: undefined,
					tailscale: provider === 'tailscale' && authKey ? { authKey } : undefined
				})
			);
			authKey = '';
			cfToken = '';
			toast('Saved public links');
		} catch (err) {
			publishProblem = (err as Error).message;
		} finally {
			savingPublish = false;
		}
	}

	const providerChoices: { v: ProviderName; t: string; d: string }[] = [
		{ v: 'off', t: 'Off', d: 'Functions are reached only on this machine.' },
		{
			v: 'domain',
			t: 'Your own domain',
			d: 'Yōkify answers on ports 80 and 443 and gets certificates from Let’s Encrypt.'
		},
		{
			v: 'cloudflare',
			t: 'Cloudflare Tunnel',
			d: 'A domain on Cloudflare, with no ports to open. Cloudflare sees the traffic.'
		},
		{
			v: 'tailscale',
			t: 'Tailscale Funnel',
			d: 'Each public function gets its own device on your tailnet, at a ts.net address.'
		}
	];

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
		<section id="account" class="flex flex-col gap-2">
			<h2 class="type-heading">Account</h2>
			<div class="flex flex-wrap items-center gap-3 border-t py-3">
				<div class="min-w-40 flex-1">
					<div class="font-medium">{username}</div>
					<div class="type-label">Signed in on this browser</div>
				</div>
				<Button variant="outline" size="sm" onclick={leave} disabled={signingOut}>Sign out</Button>
			</div>
			<p class="type-label border-t pt-3">
				Forgot the password? Stop Yōkify and start it once with
				<span class="type-mono">-reset-account</span>. That deletes the account, and the next launch
				asks for a new one. Functions and settings stay.
			</p>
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
		</section>

		<Separator />

		<form id="public" class="flex flex-col gap-4" onsubmit={savePublic}>
			<div>
				<h2 class="type-heading">Public links</h2>
				<p class="mt-1 text-muted-foreground">
					Give functions an HTTPS link anyone can open. You switch each function on from its own
					page.
				</p>
			</div>
			<RadioGroup.Root bind:value={provider} class="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
				{#each providerChoices as o (o.v)}
					<Label
						for="provider-{o.v}"
						class="flex cursor-pointer items-start gap-3 rounded-xl border p-4 has-[[data-state=checked]]:border-teal has-[[data-state=checked]]:bg-teal-tint"
					>
						<RadioGroup.Item value={o.v} id="provider-{o.v}" class="mt-0.5" />
						<span class="flex flex-col gap-1">
							<span class="font-medium">{o.t}</span>
							<span class="font-normal text-muted-foreground">{o.d}</span>
						</span>
					</Label>
				{/each}
			</RadioGroup.Root>

			{#if provider === 'domain'}
				<div class="grid gap-4 sm:grid-cols-2">
					<div class="flex flex-col gap-2 sm:col-span-2">
						<Label for="pub-domain">Domain</Label>
						<Input
							id="pub-domain"
							class="type-mono"
							placeholder="apps.example.com"
							bind:value={pubDomain}
							autocapitalize="none"
							spellcheck="false"
						/>
						<span class="type-label">
							A function named web gets <span class="type-mono">
								https://web.{pubDomain || 'apps.example.com'}
							</span>.
						</span>
					</div>
					<div class="flex flex-col gap-2 sm:col-span-2">
						<Label for="pub-email">Email for Let’s Encrypt (optional)</Label>
						<Input id="pub-email" type="email" bind:value={pubEmail} />
					</div>
					<div class="flex flex-col gap-2">
						<Label for="pub-http">HTTP port</Label>
						<Input id="pub-http" type="number" min="1" max="65535" bind:value={httpPort} />
					</div>
					<div class="flex flex-col gap-2">
						<Label for="pub-https">HTTPS port</Label>
						<Input id="pub-https" type="number" min="1" max="65535" bind:value={httpsPort} />
					</div>
				</div>
				<ol class="flex list-decimal flex-col gap-1 pl-5 text-muted-foreground">
					<li>
						Add a DNS record <span class="type-mono">*.{pubDomain || 'apps.example.com'}</span> that points
						to this machine.
					</li>
					<li>
						Open ports 80 and 443 to it. If your router forwards them to other ports, enter those
						above.
					</li>
				</ol>
				<p class="type-label">Saving accepts Let’s Encrypt’s Subscriber Agreement.</p>
			{/if}
			{#if provider === 'cloudflare'}
				<div class="flex flex-col gap-2">
					<Label for="pub-cftoken">API token</Label>
					<div class="flex flex-col gap-2 sm:flex-row">
						<Input
							id="pub-cftoken"
							type="password"
							class="type-mono"
							autocomplete="off"
							placeholder={cfHasToken
								? 'Saved. Enter a new token to replace it.'
								: 'Cloudflare API token'}
							bind:value={cfToken}
						/>
						<Button
							type="button"
							variant="outline"
							disabled={findingZones || (!cfToken && !cfHasToken)}
							onclick={findZones}
						>
							Find domains
						</Button>
					</div>
					<span class="type-label">
						Create it in Cloudflare under My Profile › API Tokens, with Account · Cloudflare Tunnel
						· Edit, Zone · DNS · Edit and Zone · Zone · Read.
					</span>
				</div>
				{#if zones.length}
					<div class="flex flex-col gap-2">
						<Label for="pub-zone">Domain</Label>
						<Select.Root type="single" bind:value={zoneId}>
							<Select.Trigger id="pub-zone" class="w-full sm:w-72">
								{zone?.name ?? 'Choose a domain'}
							</Select.Trigger>
							<Select.Content>
								{#each zones as z (z.id)}
									<Select.Item value={z.id}>{z.name}</Select.Item>
								{/each}
							</Select.Content>
						</Select.Root>
						<span class="type-label">
							A function named web gets
							<span class="type-mono">https://web.{zone?.name ?? 'example.com'}</span>.
						</span>
					</div>
				{/if}
				<ol class="flex list-decimal flex-col gap-1 pl-5 text-muted-foreground">
					<li>
						Yōkify makes a tunnel and runs it in a container, <span class="type-mono">
							yokify-cloudflared
						</span>. No ports are opened.
					</li>
					<li>
						One DNS record, <span class="type-mono">*.{zone?.name ?? 'your domain'}</span>, sends
						every function's link to the tunnel. It and the records for functions' own addresses are
						marked “Managed by Yōkify”. Records you made are never changed: a function whose name is
						taken says so.
					</li>
					<li>
						For own addresses on other domains, give the token those domains too, or All zones.
					</li>
					<li>Choosing another way to serve links deletes the tunnel and Yōkify’s records.</li>
				</ol>
				<p class="type-label">Cloudflare decrypts the traffic on its way to Yōkify.</p>
			{/if}
			{#if provider === 'tailscale'}
				<div class="flex flex-col gap-2">
					<Label for="pub-authkey">Auth key or OAuth client secret</Label>
					<Input
						id="pub-authkey"
						type="password"
						class="type-mono"
						autocomplete="off"
						placeholder={hasAuthKey
							? 'Saved. Enter a new key to replace it.'
							: 'tskey-auth-… or tskey-client-…'}
						bind:value={authKey}
					/>
					<span class="type-label">
						An auth key must be reusable and tagged <span class="type-mono">tag:yokify</span>, and
						stops working for new devices when it expires. An OAuth client secret never expires:
						give its client the Auth Keys write scope and <span class="type-mono">tag:yokify</span>.
					</span>
				</div>
				<ol class="flex list-decimal flex-col gap-1 pl-5 text-muted-foreground">
					<li>In the Tailscale admin console, turn on MagicDNS and HTTPS certificates.</li>
					<li>
						In the access policy, let the tag use Funnel:
						<span class="type-mono">
							{'"nodeAttrs": [{"target": ["tag:yokify"], "attr": ["funnel"]}]'}
						</span>
					</li>
					<li>
						Turn on Public for a function. Its link is
						<span class="type-mono">https://&lt;name&gt;.&lt;tailnet&gt;.ts.net</span>.
					</li>
				</ol>
				<p class="type-label">
					Each public function runs its own Tailscale device inside Yōkify, about 20–30 MB of memory
					each.
				</p>
			{/if}

			<div class="flex items-start justify-between gap-6 border-t pt-4">
				<div>
					<Label for="dashboard-public">Publish the dashboard</Label>
					<p class="mt-1 text-muted-foreground">
						Reach this dashboard at its own link, behind sign-in. Connecting GitHub still works only
						on this machine.
					</p>
					{#if dashboardPublic && dashboardUrl}
						<a
							href={dashboardUrl}
							target="_blank"
							rel="noreferrer"
							class="type-mono text-teal underline-offset-4 hover:underline"
						>
							{dashboardUrl}
						</a>
					{/if}
					{#if dashboardPublic && dashboardPending}
						<p class="type-label">Getting the link…</p>
					{/if}
					{#if dashboardError}<p class="type-label text-destructive">{dashboardError}</p>{/if}
				</div>
				<Switch id="dashboard-public" bind:checked={dashboardPublic} />
			</div>

			{#if pubStatus}
				<p class="flex items-center gap-2 text-muted-foreground" role="status">
					<span
						class="size-1.5 rounded-full {pubStatus.state === 'running'
							? 'bg-teal'
							: pubStatus.state === 'error'
								? 'bg-destructive'
								: 'bg-ink-3'}"
					></span>
					{statusText(pubStatus)}
				</p>
			{/if}
			{#if publishProblem}<p role="alert" class="text-sm text-destructive">{publishProblem}</p>{/if}
			<div><Button type="submit" disabled={savingPublish}>Save</Button></div>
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
