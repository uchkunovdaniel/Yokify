<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import * as Breadcrumb from '#lib/components/ui/breadcrumb/index.js';
	import PageHeader from '#lib/components/page-header.svelte';
	import { goto } from '$app/navigation';
	import { api, apiStream } from '#lib/api.js';
	import LogView from '#lib/components/log-view.svelte';
	import type { LogLine } from '#lib/types.js';
	import FolderOpen from '@lucide/svelte/icons/folder-open';

	/** Yōkipack's build settings. An empty field means "none". */
	type Plan = {
		Image: string;
		InstallFiles: string[] | null;
		Install: string;
		Build: string;
		Run: string;
	};
	type Detection = { containerfile: string; detected: boolean; plan: Plan };
	/** One line of the build route's streamed answer. */
	type BuildEvent = { log?: string; id?: string; error?: string };

	let repo = $state('');
	let files = $state<File[]>([]);
	let picker = $state<HTMLInputElement>();
	let name = $state('');
	let port = $state('');
	let image = $state('');
	let source = $state('image');
	let creating = $state(false);
	let branch = $state('main');

	// What Yōkipack found in the picked folder.
	let detecting = $state(false);
	let detection = $state<Detection | null>(null);
	let plan = $state<Plan | null>(null);
	let preview = $state({ dockerfile: '', error: '' });

	// Output of the running folder build, shown under the form.
	let buildLog = $state<LogLine[]>([]);
	let logBox = $state<HTMLElement>();
	const clock = () => new Date().toTimeString().slice(0, 8);
	const addLog = (level: LogLine['level'], text: string) =>
		buildLog.push({ t: clock(), level, text });

	// Follow the newest line, like a terminal.
	$effect(() => {
		if (!buildLog.length) return;
		const el = logBox?.querySelector('[role=log]');
		if (el) el.scrollTop = el.scrollHeight;
	});

	const repos: string[] = [];
	const portDetected = '';
	const yokipackPort = '8080'; // Yōkipack's default when no port is given

	const fields = [
		{ key: 'Image', label: 'Image' },
		{ key: 'Install', label: 'Install' },
		{ key: 'Build', label: 'Build' },
		{ key: 'Run', label: 'Run' }
	] as const;

	// Paths inside the picked folder: "my-app/src/a.js" becomes "src/a.js".
	const inside = (f: File) => f.webkitRelativePath.slice(f.webkitRelativePath.indexOf('/') + 1);
	const folder = $derived(files[0]?.webkitRelativePath.split('/')[0] ?? '');

	const sources = [
		{ v: 'image', t: 'Container image', d: 'Any image from Docker Hub or another registry.' },
		{ v: 'git', t: 'Git repository', d: 'GitHub, GitLab or Bitbucket. Redeploys on push.' },
		{ v: 'folder', t: 'Folder on this machine', d: 'Same as yokify deploy ./path.' }
	];

	// Never worth uploading: dependencies are installed again by the build.
	const skipped = /(^|\/)(node_modules|\.git)\//;

	function slug(s: string) {
		return s
			.toLowerCase()
			.replace(/[^a-z0-9]+/g, '-')
			.replace(/^-+|-+$/g, '');
	}

	/** The picked folder as form data, the way the server expects it. */
	function folderForm() {
		const body = new FormData();
		for (const f of files) {
			const path = inside(f);
			if (skipped.test(path)) continue;
			body.append('files', f);
			body.append('paths', path);
		}
		return body;
	}

	async function pick(list: FileList | null) {
		files = [...(list ?? [])];
		detection = plan = null;
		if (!files.length) return;
		detecting = true;
		try {
			detection = await api<Detection>(fetch, '/yokipack/detect', {
				method: 'POST',
				body: folderForm()
			});
			plan = { ...detection.plan };
			if (!port) port = yokipackPort;
		} catch (err) {
			toast.error((err as Error).message);
		} finally {
			detecting = false;
		}
	}

	// Keep the Dockerfile preview in step with the settings, rendered by Yōkipack.
	let renders = 0;
	$effect(() => {
		if (!plan || detection?.containerfile) return;
		const body = JSON.stringify({ plan, port: Number(port) || 0 });
		const id = ++renders;
		const timer = setTimeout(async () => {
			try {
				const res = await api<{ dockerfile: string }>(fetch, '/yokipack/render', {
					method: 'POST',
					headers: { 'Content-Type': 'application/json' },
					body
				});
				if (id === renders) preview = { dockerfile: res.dockerfile, error: '' };
			} catch (err) {
				if (id === renders) preview = { dockerfile: '', error: (err as Error).message };
			}
		}, 200);
		return () => clearTimeout(timer);
	});

	function fromImage() {
		const containerPort = Number(port);
		return api<{ Id: string }>(fetch, '/containers', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({
				image: image.trim(),
				name: name.trim(),
				ports: containerPort ? [{ HostIP: '127.0.0.1', ContainerPort: containerPort }] : [],
				start: true
			})
		});
	}

	async function fromFolder(fnName: string) {
		const body = folderForm();
		body.append('name', fnName);
		if (port) body.append('port', port);
		if (!detection?.containerfile) body.append('plan', JSON.stringify(plan));
		buildLog = [];
		addLog('info', 'Uploading the folder');
		let id = '';
		await apiStream<BuildEvent>(fetch, '/containers/build', { method: 'POST', body }, (e) => {
			if (e.log !== undefined) addLog('info', e.log);
			if (e.error) throw new Error(e.error);
			if (e.id) id = e.id;
		});
		if (!id) throw new Error('The build stopped before it finished.');
		return { Id: id };
	}

	async function deploy(e: SubmitEvent) {
		e.preventDefault();
		if (source === 'git') {
			toast('Not connected yet', { description: 'Git deploys come later.' });
			return;
		}
		if (source === 'folder') {
			if (!detection) {
				toast.error('Choose a project folder first.');
				return;
			}
			if (!detection.containerfile && preview.error) {
				toast.error(preview.error);
				return;
			}
		}
		const fnName = name.trim() || (source === 'folder' ? slug(folder) : '');
		creating = true;
		try {
			const res = source === 'folder' ? await fromFolder(fnName) : await fromImage();
			toast(`Deployed ${fnName || image.trim()}`);
			await goto(`/functions/${fnName || res.Id.slice(0, 12)}`);
		} catch (err) {
			const message = (err as Error).message;
			if (source === 'folder') addLog('error', message);
			toast.error(message);
			creating = false;
		}
	}
</script>

<PageHeader>
	{#snippet title()}
		<Breadcrumb.Root>
			<Breadcrumb.List class="type-heading">
				<Breadcrumb.Item>
					<Breadcrumb.Link href="/" class="text-muted-foreground">Functions</Breadcrumb.Link>
				</Breadcrumb.Item>
				<Breadcrumb.Separator>/</Breadcrumb.Separator>
				<Breadcrumb.Item>
					<Breadcrumb.Page class="font-semibold">New function</Breadcrumb.Page>
				</Breadcrumb.Item>
			</Breadcrumb.List>
		</Breadcrumb.Root>
	{/snippet}
</PageHeader>

<div class="grid gap-8 p-6 xl:grid-cols-[minmax(0,42rem)_minmax(20rem,1fr)] xl:items-start">
	<form class="flex max-w-2xl min-w-0 flex-col gap-6" onsubmit={deploy}>
		<section class="flex flex-col gap-3">
			<h2 class="type-heading">Where is the code?</h2>
			<RadioGroup.Root bind:value={source} class="grid gap-3 sm:grid-cols-3">
				{#each sources as o (o.v)}
					<Label
						for="src-{o.v}"
						class="flex cursor-pointer items-start gap-3 rounded-xl border p-4 has-[[data-state=checked]]:border-teal has-[[data-state=checked]]:bg-teal-tint"
					>
						<RadioGroup.Item value={o.v} id="src-{o.v}" class="mt-0.5" />
						<span class="flex flex-col gap-1">
							<span class="font-medium">{o.t}</span>
							<span class="font-normal text-muted-foreground">{o.d}</span>
						</span>
					</Label>
				{/each}
			</RadioGroup.Root>
		</section>

		{#if source === 'image'}
			<div class="flex flex-col gap-2">
				<Label for="image">Image</Label>
				<Input
					id="image"
					class="type-mono"
					placeholder="docker.io/library/nginx:alpine"
					required
					bind:value={image}
				/>
				<span class="type-label">Pulled from the registry if it isn't on this machine yet.</span>
			</div>
		{:else if source === 'git'}
			<div class="grid gap-4 sm:grid-cols-[minmax(0,1fr)_160px]">
				<div class="flex flex-col gap-2">
					<Label for="repo">Repository</Label>
					<Select.Root type="single" bind:value={repo}>
						<Select.Trigger id="repo" class="w-full">
							{repo || 'Connect a Git account first'}
						</Select.Trigger>
						<Select.Content>
							{#each repos as r (r)}<Select.Item value={r}>{r}</Select.Item>{/each}
						</Select.Content>
					</Select.Root>
				</div>
				<div class="flex flex-col gap-2">
					<Label for="branch">Branch</Label>
					<Input id="branch" class="type-mono" bind:value={branch} />
				</div>
			</div>
		{:else}
			<div class="flex flex-col gap-2">
				<Label for="folder">Project folder</Label>
				<div class="flex min-w-0 items-center gap-3">
					<Button
						type="button"
						variant="outline"
						disabled={detecting}
						onclick={() => picker?.click()}
					>
						<FolderOpen />
						{folder ? 'Change folder' : 'Choose folder…'}
					</Button>
					<span class="type-mono truncate text-muted-foreground">
						{folder ? `${folder} · ${files.length} files` : 'No folder chosen'}
					</span>
				</div>
				<input
					bind:this={picker}
					id="folder"
					type="file"
					webkitdirectory
					class="hidden"
					onchange={(e) => pick(e.currentTarget.files)}
				/>
				<span class="type-label">
					{#if detecting}
						Yōkipack is looking at the project…
					{:else if detection?.containerfile}
						Built with the folder's own {detection.containerfile}.
					{:else}
						node_modules and .git are not uploaded.
					{/if}
				</span>
			</div>

			{#if plan && detection && !detection.containerfile}
				<section class="flex flex-col">
					<h2 class="type-heading">Build settings</h2>
					<p class="mt-1 mb-3 max-w-[60ch] text-muted-foreground">
						{detection.detected
							? "Yōkipack's suggestions for this project. Change anything that's off."
							: "Yōkipack doesn't know this kind of project yet. Enter at least the image and the run command."}
					</p>
					{#each fields as f (f.key)}
						<div
							class="grid grid-cols-[96px_minmax(0,1fr)_72px] items-center gap-3 border-b py-2.5"
						>
							<Label for="plan-{f.key}">{f.label}</Label>
							<Input id="plan-{f.key}" class="type-mono h-7" bind:value={plan[f.key]} />
							{#if !detection.detected}
								<span></span>
							{:else if plan[f.key] === detection.plan[f.key]}
								<Badge class="bg-teal-tint text-teal">Detected</Badge>
							{:else}
								<span class="type-label">Edited</span>
							{/if}
						</div>
					{/each}
					<div class="mt-3">
						<Button
							type="button"
							variant="outline"
							size="sm"
							onclick={() => detection && (plan = { ...detection.plan })}
						>
							Reset to detected
						</Button>
					</div>
				</section>

				<section class="flex flex-col gap-2">
					<h2 class="type-label tracking-wider uppercase">Dockerfile preview</h2>
					{#if preview.error}
						<p class="rounded-lg border p-4 text-muted-foreground">{preview.error}</p>
					{:else}
						<pre
							class="type-mono overflow-x-auto rounded-lg border bg-surface p-4">{preview.dockerfile}</pre>
					{/if}
				</section>
			{/if}
		{/if}

		<div class="grid gap-4 sm:grid-cols-[minmax(0,1fr)_160px]">
			<div class="flex flex-col gap-2">
				<Label for="name">Name</Label>
				<Input
					id="name"
					class="type-mono"
					pattern="[a-z0-9]([a-z0-9-]*[a-z0-9])?"
					bind:value={name}
				/>
				<span class="type-label">Lowercase letters, numbers and dashes.</span>
			</div>
			<div class="flex flex-col gap-2">
				<Label for="port" class="flex items-center gap-2">
					Port
					{#if port && port === portDetected}<Badge class="bg-teal-tint text-teal">
							Detected
						</Badge>{/if}
				</Label>
				<Input id="port" class="type-mono" inputmode="numeric" pattern="[0-9]*" bind:value={port} />
				<span class="type-label">The port the app listens on.</span>
			</div>
		</div>

		{#if source === 'git'}
			<p class="text-muted-foreground">
				Yōkify detects the rest (image, install, build and run) and shows it on the Build tab before
				the first deploy finishes.
			</p>
		{/if}
		<div class="flex gap-2">
			<Button type="submit" disabled={creating || detecting}>
				{creating ? (source === 'folder' ? 'Building…' : 'Deploying…') : 'Deploy'}
			</Button>
			<Button variant="outline" href="/">Cancel</Button>
		</div>
	</form>
	{#if source === 'folder'}
		<section class="flex min-w-0 flex-col gap-2 xl:sticky xl:top-6" bind:this={logBox}>
			<h2 class="type-label tracking-wider uppercase">Build log</h2>
			{#if buildLog.length}
				<LogView lines={buildLog} wrap class="h-[min(640px,70vh)]" />
			{:else}
				<p class="rounded-lg border border-dashed p-4 text-muted-foreground">
					The build output shows here when you deploy.
				</p>
			{/if}
		</section>
	{/if}
</div>
