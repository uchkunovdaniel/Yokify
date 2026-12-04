<script lang="ts">
	import { untrack } from 'svelte';
	import { page } from '$app/state';
	import { toast } from 'svelte-sonner';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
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
	import { type LogLine } from '#lib/types.js';
	import { goto, invalidate } from '$app/navigation';
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';

	import { api } from '#lib/api.js';
	import { buildFolder, folderForm } from '#lib/folder.js';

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
			toast.error((e as Error).message, { id });
		} finally {
			deploying = false;
		}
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

	// Build settings suggested by Yōkipack. "Detected" until someone edits the value.
	const detected = { image: '', install: '', build: '', port: '', run: '' };

	let build = $state(untrack(() => ({ ...detected })));
	const fields = [
		{ key: 'image', label: 'Image' },
		{ key: 'install', label: 'Install' },
		{ key: 'build', label: 'Build' },
		{ key: 'port', label: 'Port' },
		{ key: 'run', label: 'Run' }
	] as const;

	const dockerfile = $derived(
		[
			`FROM ${build.image}`,
			'WORKDIR /app',
			'COPY package.json package-lock.json ./',
			`RUN ${build.install}`,
			'COPY . .',
			`RUN ${build.build}`,
			`ENV PORT=${build.port}`,
			`EXPOSE ${build.port}`,
			`CMD ${build.run}`
		].join('\n')
	);

	let autoStop = $state(false);
	let idleAfter = $state('15');

	let env = $state<{ key: string; value: string; secret: boolean; shown: boolean }[]>([]);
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
					<dt class="text-muted-foreground">Requests · 24 h</dt>
					<dd class="tabular">{fn.requests24h?.toLocaleString('en-US') ?? '—'}</dd>
					<dt class="text-muted-foreground">Engine</dt>
					<dd>Podman</dd>
				</dl>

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

		<!-- Build: settings suggested by Yōkipack -->
		<Tabs.Content value="build" class="grid gap-8 p-6 lg:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)]">
			<form
				class="flex flex-col"
				onsubmit={(e) => {
					e.preventDefault();
					toast('Saved build settings', { description: 'Deploy to apply' });
				}}
			>
				<p class="mb-4 max-w-[60ch] text-muted-foreground">
					Yōkipack's suggestions for this project.
				</p>
				{#each fields as f (f.key)}
					<div class="grid grid-cols-[96px_minmax(0,1fr)_72px] items-center gap-3 border-b py-2.5">
						<Label for={f.key}>{f.label}</Label>
						<Input id={f.key} class="type-mono h-7" bind:value={build[f.key]} />
						{#if build[f.key] === detected[f.key]}
							<Badge class="bg-teal-tint text-teal">Detected</Badge>
						{:else}
							<span class="type-label">Edited</span>
						{/if}
					</div>
				{/each}
				<div class="mt-5 flex gap-2">
					<Button type="submit">Save</Button>
					<Button variant="outline" type="button" onclick={() => (build = { ...detected })}>
						Reset to detected
					</Button>
				</div>
			</form>
			<section class="flex flex-col gap-2">
				<h2 class="type-label tracking-wider uppercase">Dockerfile preview</h2>
				<pre class="type-mono overflow-x-auto rounded-lg border bg-surface p-4">{dockerfile}</pre>
			</section>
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
			<p class="text-muted-foreground">
				Variables are passed to the container on the next deploy. Secrets stay hidden until you show
				them.
			</p>
			<Table.Root>
				<Table.Header>
					<Table.Row class="hover:bg-transparent">
						<Table.Head class="type-label">Name</Table.Head>
						<Table.Head class="type-label">Value</Table.Head>
						<Table.Head><span class="sr-only">Actions</span></Table.Head>
					</Table.Row>
				</Table.Header>
				<Table.Body>
					{#each env as v (v.key)}
						<Table.Row class="h-11">
							<Table.Cell class="type-mono">{v.key}</Table.Cell>
							<Table.Cell class="type-mono text-muted-foreground">
								{v.shown ? v.value : '••••••••••••'}
							</Table.Cell>
							<Table.Cell class="text-right">
								{#if v.secret}
									<Button variant="ghost" size="sm" onclick={() => (v.shown = !v.shown)}>
										{v.shown ? 'Hide' : 'Show'}
									</Button>
								{/if}
							</Table.Cell>
						</Table.Row>
					{/each}
				</Table.Body>
			</Table.Root>
			<div><Button variant="outline">Add variable</Button></div>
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
