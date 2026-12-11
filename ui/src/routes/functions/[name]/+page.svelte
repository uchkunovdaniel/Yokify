<script lang="ts">
	import { untrack } from 'svelte';
	import { page } from '$app/state';
	import { toast } from 'svelte-sonner';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { Separator } from '#lib/components/ui/separator/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import * as Breadcrumb from '#lib/components/ui/breadcrumb/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import PageHeader from '#lib/components/page-header.svelte';
	import StatusDot from '#lib/components/status-dot.svelte';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import LogView from '#lib/components/log-view.svelte';
	import BuildSettings from '#lib/components/build-settings.svelte';
	import EnvEditor from '#lib/components/env-editor.svelte';
	import OwnAddresses from '#lib/components/own-addresses.svelte';
	import { type LogLine, type Plan } from '#lib/types.js';
	import { goto, invalidate } from '$app/navigation';
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';

	import CopyIcon from '@lucide/svelte/icons/copy';
	import { publicNameProblem, setPublic } from '#lib/publish.js';
	import { api } from '#lib/api.js';
	import { buildFolder, folderForm, streamBuild } from '#lib/folder.js';
	import { envProblem, fromSettings, toApiEnv, type EnvRow } from '#lib/env.js';

	let { data } = $props();
	const fn = $derived(data.fn);

	let busy = $state(false);

	async function act(action: 'start' | 'stop') {
		if (!fn) return;
		busy = true;
		try {
			await api(fetch, `/containers/${fn.id}/${action}`, { method: 'POST' });
			toast(action === 'start' ? `Started ${fn.name}` : `Stopped ${fn.name}`);
			await invalidate('app:containers');
		} catch (e) {
			toast.error((e as Error).message);
		} finally {
			busy = false;
		}
	}

	let deploying = $state(false);

	// While a deploy runs, refresh the page every 2 seconds, so the deployment
	// shows up in the history with its Build log to follow.
	$effect(() => {
		if (!deploying) return;
		const timer = setInterval(() => invalidate('app:containers'), 2000);
		return () => clearInterval(timer);
	});
	let folderPicker = $state<HTMLInputElement>();

	// Deploys the function again the way it was last deployed. A folder can't be
	// read again without asking, so for a folder function this opens the picker.
	function deploy() {
		if (!fn || !data.saved) return;
		if (data.saved.source === 'folder') folderPicker?.click();
		else if (data.saved.source === 'git')
			void deployAgain(() =>
				streamBuild(
					fetch,
					`/functions/${encodeURIComponent(fn.name)}/deploy`,
					{ method: 'POST' },
					() => {}
				)
			);
		else
			void deployAgain(() =>
				api(fetch, `/functions/${encodeURIComponent(fn.name)}/deploy`, { method: 'POST' })
			);
	}

	function deployFolder(list: FileList | null) {
		const files = [...(list ?? [])];
		if (folderPicker) folderPicker.value = ''; // so the same folder can be picked next time
		if (!fn || !data.saved || !files.length) return;
		const body = folderForm(files);
		body.append('name', fn.name);
		const { port, plan } = data.saved.settings;
		if (port) body.append('port', String(port));
		if (plan) body.append('plan', JSON.stringify(plan));
		void deployAgain(() => buildFolder(fetch, body, () => {}));
	}

	// The deployments Roll back can return to, newest first.
	const rollbackTo = $derived(data.saved?.rollbackTo ?? []);

	// Deploys an earlier version again, with the function's current settings:
	// the deployment given, or else the newest one there is. The running
	// version keeps serving if it doesn't come up.
	function rollBack(deployment = rollbackTo[0]) {
		if (!fn || deployment === undefined) return;
		const path = `/functions/${encodeURIComponent(fn.name)}/rollback?deployment=${deployment}`;
		void deployAgain(() => api(fetch, path, { method: 'POST' }), {
			doing: 'Rolling back',
			done: 'Rolled back'
		});
	}

	async function deployAgain(
		run: () => Promise<unknown>,
		labels = { doing: 'Deploying', done: 'Deployed' }
	) {
		if (!fn) return;
		deploying = true;
		const id = toast.loading(`${labels.doing} ${fn.name}…`);
		try {
			await run();
			toast.success(`${labels.done} ${fn.name}`, { id });
			await invalidate('app:containers');
		} catch (e) {
			const message = (e as Error).message;
			// "Already on a1b2c3d" is not a failure: there is nothing new to deploy.
			if (message.startsWith('Already on')) toast(message, { id });
			else toast.error(message, { id });
		} finally {
			deploying = false;
		}
	}

	const pub = $derived({
		on: data.saved?.public ?? false,
		url: data.saved?.publicUrl ?? '',
		error: data.saved?.publicError ?? '',
		pending: data.saved?.publicPending ?? false,
		hosts: (data.saved?.publicHosts ?? []).filter((h) => h.url)
	});
	// The switch's own position: it follows the saved flag, and goes back when
	// a change fails.
	let publicOn = $derived(pub.on);
	let switchingPublic = $state(false);

	// While the link is on its way, check again every two seconds.
	$effect(() => {
		if (!pub.on || !pub.pending) return;
		const timer = setInterval(() => invalidate('app:containers'), 2000);
		return () => clearInterval(timer);
	});

	// Why the Public switch can't be used, or '' when it can.
	const publicBlocked = $derived.by(() => {
		if (!fn || !data.saved) return 'Yōkify has no record of deploying this function.';
		if (!pub.on) {
			const problem = publicNameProblem(fn.name);
			if (problem) return problem;
			if ((data.publish?.provider ?? 'off') === 'off')
				return 'Choose how public links are served in Settings first.';
		}
		return '';
	});

	async function togglePublic(next: boolean) {
		if (!fn) return;
		switchingPublic = true;
		try {
			const res = await setPublic(fetch, fn.name, next);
			await invalidate('app:containers');
			if (!next) toast(`${fn.name} is private again`);
			else if (res.publicPending) toast(`${fn.name} is getting a public link`);
			else toast(`${fn.name} has a public link`);
		} catch (e) {
			publicOn = !next;
			toast.error((e as Error).message);
		} finally {
			switchingPublic = false;
		}
	}

	async function copyLink() {
		await navigator.clipboard.writeText(pub.url);
		toast('Copied the link');
	}

	let removing = $state(false);

	const count = (n: number, what: string) => `${n} ${what}${n === 1 ? '' : 's'}`;

	// A function Yōkify deployed goes with its history and kept images. A
	// container made outside Yōkify only loses the container.
	async function remove() {
		if (!fn) return;
		removing = true;
		try {
			if (data.saved) {
				const path = `/functions/${encodeURIComponent(fn.name)}`;
				const gone = await api<{ deployments: number; images: number }>(fetch, path, {
					method: 'DELETE'
				});
				toast(`Removed ${fn.name}`, {
					description: `Deleted ${count(gone.deployments, 'deployment')} and ${count(gone.images, 'image')}.`
				});
			} else {
				await api(fetch, `/containers/${fn.id}`, { method: 'DELETE' });
				toast(`Removed ${fn.name}`);
			}
			await goto('/');
		} catch (e) {
			toast.error((e as Error).message);
			removing = false;
		}
	}

	const history = $derived(data.history);
	let log = $state({ lines: [] as LogLine[], paused: true });

	// The editors work on copies of the saved settings. A refresh hands over new
	// objects with the same content, which must not replace unsaved edits, so the
	// copies are seeded again only when the saved content changes.
	const planKey = $derived(JSON.stringify(data.saved?.settings.plan ?? null));
	let plan = $state<Plan | null>(null);
	$effect(() => {
		void planKey;
		const saved = untrack(() => data.saved?.settings.plan ?? null);
		plan = saved ? { ...saved } : null;
	});
	let savingPlan = $state(false);
	let preview = $state('');

	// Keep the Dockerfile preview in step with the settings, rendered by Yōkipack.
	const buildEnv = $derived(Object.keys(data.saved?.settings.env ?? {}).length > 0);
	const savedPort = $derived(data.saved?.settings.port ?? 0);
	let renders = 0;
	$effect(() => {
		if (!plan) return;
		const body = JSON.stringify({ plan, port: savedPort, buildEnv });
		const id = ++renders;
		const timer = setTimeout(async () => {
			try {
				const res = await api<{ dockerfile: string }>(fetch, '/yokipack/render', {
					method: 'POST',
					headers: { 'Content-Type': 'application/json' },
					body
				});
				if (id === renders) preview = res.dockerfile;
			} catch (e) {
				if (id === renders) preview = (e as Error).message;
			}
		}, 300);
		return () => clearTimeout(timer);
	});

	async function savePlan() {
		if (!fn) return;
		savingPlan = true;
		try {
			await api(fetch, `/functions/${encodeURIComponent(fn.name)}/plan`, {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(plan)
			});
			toast('Saved build settings', { description: 'It applies on the next deploy.' });
			await invalidate('app:containers');
		} catch (e) {
			toast.error((e as Error).message);
		} finally {
			savingPlan = false;
		}
	}

	let autoStop = $state(false);
	let idleAfter = $state('15');

	const envKey = $derived(
		JSON.stringify([data.saved?.settings.env ?? {}, data.saved?.settings.secrets ?? []])
	);
	let envRows = $state<EnvRow[]>([]);
	$effect(() => {
		void envKey;
		envRows = untrack(() => fromSettings(data.saved?.settings.env, data.saved?.settings.secrets));
	});
	let savingEnv = $state(false);

	// The answer is the plain value, not JSON, so this doesn't go through api().
	async function reveal(name: string) {
		let res: Response;
		try {
			res = await fetch(
				`/api/functions/${encodeURIComponent(fn!.name)}/env/${encodeURIComponent(name)}`
			);
		} catch {
			throw new Error('The Yōkify server is not running.');
		}
		const text = await res.text();
		if (!res.ok) throw new Error(text.trim() || `The server answered ${res.status}.`);
		return text;
	}

	async function saveEnv() {
		if (!fn) return;
		const problem = envProblem(envRows);
		if (problem) {
			toast.error(problem);
			return;
		}
		savingEnv = true;
		try {
			await api(fetch, `/functions/${encodeURIComponent(fn.name)}/env`, {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(toApiEnv(envRows))
			});
			toast('Saved variables', { description: 'It applies on the next deploy.' });
			await invalidate('app:containers');
		} catch (e) {
			toast.error((e as Error).message);
		} finally {
			savingEnv = false;
		}
	}
</script>

{#if fn}
	<PageHeader>
		{#snippet title()}
			<Breadcrumb.Root>
				<Breadcrumb.List class="type-heading">
					<Breadcrumb.Item>
						<Breadcrumb.Link href="/" class="text-muted-foreground">Functions</Breadcrumb.Link>
					</Breadcrumb.Item>
					<Breadcrumb.Separator>/</Breadcrumb.Separator>
					<Breadcrumb.Item>
						<Breadcrumb.Page class="font-semibold">{fn.name}</Breadcrumb.Page>
					</Breadcrumb.Item>
				</Breadcrumb.List>
			</Breadcrumb.Root>
		{/snippet}
		{#snippet actions()}
			{#if fn.address}
				<Button
					target="_blank"
					href="http://{fn.address}"
					class="bg-teal text-primary-foreground hover:bg-teal/85"
				>
					Open app
				</Button>
			{/if}
			<Button
				variant="outline"
				disabled={busy}
				onclick={() => act(fn.status === 'Running' ? 'stop' : 'start')}
			>
				{fn.status === 'Running' ? 'Stop' : 'Start'}
			</Button>
			<!-- A disabled button gets no pointer events, so the span shows why. -->
			<span
				title={rollbackTo.length
					? `Return to deployment #${rollbackTo[0]}`
					: 'There is no earlier version to roll back to'}
			>
				<Button
					variant="outline"
					disabled={deploying || !rollbackTo.length}
					onclick={() => rollBack()}
				>
					Roll back
				</Button>
			</span>
			<Button
				disabled={deploying || !data.saved}
				title={data.saved ? undefined : 'Yōkify has no record of deploying this function'}
				onclick={deploy}
			>
				{deploying ? 'Deploying…' : 'Deploy'}
			</Button>
			<input
				bind:this={folderPicker}
				type="file"
				webkitdirectory
				hidden
				onchange={(e) => deployFolder(e.currentTarget.files)}
			/>
		{/snippet}
	</PageHeader>

	<Tabs.Root value="overview" class="gap-0">
		<div class="border-b px-6">
			<Tabs.List variant="line" class="h-11">
				<Tabs.Trigger value="overview">Overview</Tabs.Trigger>
				<Tabs.Trigger value="build">Build</Tabs.Trigger>
				<Tabs.Trigger value="logs">Logs</Tabs.Trigger>
				<Tabs.Trigger value="environment">Environment</Tabs.Trigger>
			</Tabs.List>
		</div>

		<!-- Overview -->
		<Tabs.Content
			value="overview"
			class="grid gap-8 p-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]"
		>
			<section class="flex flex-col gap-3">
				<h2 class="type-heading">Details</h2>
				<dl class="grid grid-cols-[120px_minmax(0,1fr)] gap-x-4 gap-y-3">
					<dt class="text-muted-foreground">Status</dt>
					<dd><StatusDot status={fn.status} /></dd>
					<dt class="text-muted-foreground">Container</dt>
					<dd class="type-mono">{fn.id.slice(0, 12)}</dd>
					<dt class="text-muted-foreground">Image</dt>
					<dd class="type-mono">{fn.image}</dd>
					<dt class="text-muted-foreground">Address</dt>
					<dd class="type-mono">
						{#if fn.address}<a
								target="_blank"
								href="http://{fn.address}"
								class="text-teal underline-offset-4 hover:underline"
							>
								{fn.address}
							</a>{:else}—{/if}
					</dd>
					<dt class="text-muted-foreground">Public link</dt>
					<dd class="type-mono flex flex-col">
						{#if pub.on && (pub.url || pub.hosts.length)}
							{#each [...pub.hosts.map((h) => h.url ?? ''), pub.url].filter(Boolean) as url (url)}
								<a
									target="_blank"
									rel="noreferrer"
									href={url}
									class="text-teal underline-offset-4 hover:underline"
								>
									{url}
								</a>
							{/each}
						{:else}—{/if}
					</dd>
					<dt class="text-muted-foreground">Requests · 24 h</dt>
					<dd class="tabular">{fn.requests24h?.toLocaleString('en-US') ?? '—'}</dd>
					<dt class="text-muted-foreground">Engine</dt>
					<dd>Podman</dd>
				</dl>

				<Separator class="my-3" />

				<div class="flex items-start justify-between gap-6">
					<div>
						<Label for="public" class="type-heading">Public</Label>
						<p class="mt-1 max-w-[52ch] text-muted-foreground">
							Anyone with the link can open this function over HTTPS.
						</p>
						{#if pub.on && pub.url}
							<div class="mt-2 flex items-center gap-2">
								<span class="type-mono">{pub.url}</span>
								<Button
									variant="ghost"
									size="icon-sm"
									aria-label="Copy the link"
									onclick={copyLink}
								>
									<CopyIcon />
								</Button>
							</div>
						{/if}
						{#if pub.on && pub.error}
							<p class="type-label mt-1 text-destructive">{pub.error}</p>
						{/if}
						{#if pub.on && pub.pending}
							<p class="type-label mt-1">Getting the link…</p>
						{/if}
						{#if publicBlocked}<p class="type-label mt-1">{publicBlocked}</p>{/if}
					</div>
					<Switch
						id="public"
						bind:checked={publicOn}
						onCheckedChange={togglePublic}
						disabled={!!publicBlocked || switchingPublic}
					/>
				</div>

				{#if fn && data.saved}
					<Separator class="my-3" />
					<OwnAddresses
						name={fn.name}
						saved={data.saved.hostnames ?? []}
						links={pub.on ? (data.saved.publicHosts ?? []) : []}
						cloudflare={data.publish?.provider === 'cloudflare'}
					/>
				{/if}

				<Separator class="my-3" />

				<div class="flex items-start justify-between gap-6">
					<div>
						<Label for="autostop" class="type-heading">Stop when idle</Label>
						<p class="mt-1 max-w-[52ch] text-muted-foreground">
							Stops the container after a period with no requests and starts it on the next one. The
							first request then waits for the start.
						</p>
					</div>
					<Switch id="autostop" bind:checked={autoStop} />
				</div>
				{#if autoStop}
					<div class="flex items-center gap-3">
						<Label for="idle">Stop after</Label>
						<Select.Root type="single" bind:value={idleAfter}>
							<Select.Trigger id="idle" class="w-32">{idleAfter} minutes</Select.Trigger>
							<Select.Content>
								{#each ['5', '15', '30', '60'] as m (m)}
									<Select.Item value={m}>{m} minutes</Select.Item>
								{/each}
							</Select.Content>
						</Select.Root>
					</div>
				{/if}
				<Separator class="my-3" />
				<div class="flex items-start justify-between gap-6">
					<div>
						<h3 class="type-heading">Remove function</h3>
						<p class="mt-1 max-w-[52ch] text-muted-foreground">
							{data.saved
								? 'Stops and deletes the container, its deployment history and the images kept to roll back to.'
								: 'Stops and deletes the container. The image stays, so you can deploy it again.'}
						</p>
					</div>
					<AlertDialog.Root>
						<AlertDialog.Trigger>
							{#snippet child({ props })}
								<Button {...props} variant="destructive" disabled={removing}>Remove</Button>
							{/snippet}
						</AlertDialog.Trigger>
						<AlertDialog.Content>
							<AlertDialog.Header>
								<AlertDialog.Title>Remove {fn.name}?</AlertDialog.Title>
								<AlertDialog.Description>
									{#if data.saved}
										The container is stopped and deleted, with its deployment history and the images
										kept to roll back to. This can't be undone. Tagged images such as
										<span class="type-mono" style="word-break: break-all">{fn.image}</span> stay.
									{:else}
										The container is stopped and deleted. This can't be undone. The image
										<span class="type-mono" style="word-break: break-all">{fn.image}</span> stays.
									{/if}
								</AlertDialog.Description>
							</AlertDialog.Header>
							<AlertDialog.Footer>
								<AlertDialog.Cancel>Cancel</AlertDialog.Cancel>
								<AlertDialog.Action variant="destructive" onclick={remove}>
									Remove
								</AlertDialog.Action>
							</AlertDialog.Footer>
						</AlertDialog.Content>
					</AlertDialog.Root>
				</div>
			</section>

			<section class="flex flex-col gap-3">
				<h2 class="type-heading">Deployments</h2>
				<Table.Root>
					<Table.Body>
						{#each history as d (d.id)}
							<Table.Row class="h-12">
								<Table.Cell class="w-28"><StatusDot status={d.result} /></Table.Cell>
								<Table.Cell class="w-full max-w-0">
									<div class="flex items-center gap-2">
										<span class="type-mono min-w-0 truncate text-muted-foreground">
											{d.commit
												? `${d.commit.slice(0, 7)} ${d.commitMessage}`
												: d.image || d.source}
										</span>
										{#if d.id === data.saved?.live}
											<Badge variant="secondary" class="shrink-0">Live</Badge>
										{/if}
									</div>
									<div class="type-label truncate">
										#{d.id}{d.trigger === 'manual' ? '' : ` · ${d.trigger}`} · {d.when} · {d.duration}{d.imageId
											? ' · '
											: ''}{#if d.imageId}<span class="type-mono">
												{d.imageId.slice(0, 12)}
											</span>{/if}
									</div>
								</Table.Cell>
								<Table.Cell class="text-right whitespace-nowrap">
									{#if rollbackTo.includes(d.id)}
										<Button
											variant="ghost"
											size="sm"
											disabled={deploying}
											onclick={() => rollBack(d.id)}
										>
											Roll back
										</Button>
									{/if}
									<Button variant="ghost" size="sm" href="/deployments/{d.id}">Build log</Button>
								</Table.Cell>
							</Table.Row>
						{:else}
							<Table.Row>
								<Table.Cell class="text-muted-foreground">No deployments yet.</Table.Cell>
							</Table.Row>
						{/each}
					</Table.Body>
				</Table.Root>
			</section>
		</Tabs.Content>

		<!-- Build -->
		<Tabs.Content value="build" class="grid gap-8 p-6 lg:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)]">
			{#if data.saved?.source === 'image' || !data.saved}
				<p class="text-muted-foreground">
					{fn.name} runs the image
					<span class="type-mono">{data.saved?.settings.image ?? fn.image}</span>. It has no build
					settings.
				</p>
			{:else if !plan}
				<div class="flex flex-col gap-3">
					<p class="text-muted-foreground">
						Built with the project's own Containerfile or Dockerfile.
					</p>
					{#if buildEnv}
						<p class="text-muted-foreground">
							To read the variables while building, mount them in its Dockerfile:
						</p>
						<pre
							class="type-mono overflow-x-auto rounded-lg border bg-surface p-4">RUN --mount=type=secret,id=env,target=/app/.env npm run build</pre>
					{/if}
				</div>
			{:else}
				<form
					class="flex flex-col gap-5"
					onsubmit={(e) => {
						e.preventDefault();
						void savePlan();
					}}
				>
					<BuildSettings
						bind:plan
						detected={null}
						description="The steps the next deploy builds the image with. Changes apply on the next deploy."
					/>
					<div>
						<Button type="submit" disabled={savingPlan}>
							{savingPlan ? 'Saving…' : 'Save'}
						</Button>
					</div>
				</form>
				<section class="flex flex-col gap-2">
					<h2 id="dockerfile-preview" class="type-label tracking-wider uppercase">
						Dockerfile preview
					</h2>
					<pre
						aria-labelledby="dockerfile-preview"
						class="type-mono overflow-x-auto rounded-lg border bg-surface p-4">{preview}</pre>
				</section>
			{/if}
		</Tabs.Content>

		<!-- Logs -->
		<Tabs.Content value="logs" class="flex flex-col gap-3 p-6">
			<div class="flex items-center justify-between">
				<span class="flex items-center gap-2 text-muted-foreground">
					<span class="size-1.5 rounded-full {log.paused ? 'bg-ink-3' : 'bg-running'}"></span>
					{log.paused ? 'Paused' : 'Live'}
				</span>
				<Button variant="outline" size="sm" onclick={() => (log.paused = !log.paused)}>
					{log.paused ? 'Resume' : 'Pause'}
				</Button>
			</div>
			<LogView lines={log.lines} class="h-[420px]" />
		</Tabs.Content>

		<!-- Environment -->
		<Tabs.Content value="environment" class="flex max-w-3xl flex-col gap-4 p-6">
			{#if data.saved}
				<p class="text-muted-foreground">
					Variables reach the build as a .env file and the container as its environment, on the next
					deploy. Secrets stay hidden until you show them.
				</p>
				<EnvEditor bind:rows={envRows} {reveal} />
				<div>
					<Button disabled={savingEnv} onclick={saveEnv}>
						{savingEnv ? 'Saving…' : 'Save'}
					</Button>
				</div>
			{:else}
				<p class="text-muted-foreground">
					Yōkify didn't deploy this container, so it has no saved variables.
				</p>
			{/if}
		</Tabs.Content>
	</Tabs.Root>
{:else}
	<PageHeader>
		{#snippet title()}<h1 class="type-heading">Function not found</h1>{/snippet}
	</PageHeader>
	<Empty.Root class="m-6 border">
		<Empty.Header>
			<Empty.Title class="type-heading">
				{data.error ? "Can't reach the server" : `No function called “${page.params.name}”`}
			</Empty.Title>
			<Empty.Description>
				{data.error ?? 'It may have been removed.'}
			</Empty.Description>
		</Empty.Header>
		<Empty.Content><Button variant="outline" href="/">Back to functions</Button></Empty.Content>
	</Empty.Root>
{/if}
