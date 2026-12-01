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
	import { api } from '#lib/api.js';
	import FolderOpen from '@lucide/svelte/icons/folder-open';

	let repo = $state('');
	let files = $state<File[]>([]);
	let picker = $state<HTMLInputElement>();
	const folder = $derived(files[0]?.webkitRelativePath.split('/')[0] ?? '');
	let name = $state('');
	let port = $state('');
	let image = $state('');
	let source = $state('image');
	let creating = $state(false);
	let branch = $state('main');

	const repos: string[] = [];
	const portDetected = '';

	const sources = [
		{ v: 'image', t: 'Container image', d: 'Any image from Docker Hub or another registry.' },
		{ v: 'git', t: 'Git repository', d: 'GitHub, GitLab or Bitbucket. Redeploys on push.' },
		{ v: 'folder', t: 'Folder on this machine', d: 'Same as yokify deploy ./path.' }
	];

	async function deploy(e: SubmitEvent) {
		e.preventDefault();
		if (source !== 'image') {
			toast('Not connected yet', { description: 'Git and folder deploys come later.' });
			return;
		}
		const containerPort = Number(port);
		creating = true;
		try {
			const res = await api<{ Id: string }>(fetch, '/containers', {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					image: image.trim(),
					name: name.trim(),
					ports: containerPort ? [{ HostIP: '127.0.0.1', ContainerPort: containerPort }] : [],
					start: true
				})
			});
			toast(`Deployed ${name.trim() || image.trim()}`);
			await goto(`/functions/${name.trim() || res.Id.slice(0, 12)}`);
		} catch (err) {
			toast.error((err as Error).message);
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

<form class="flex max-w-2xl flex-col gap-6 p-6" onsubmit={deploy}>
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
		<div class="flex min-w-0 items-center gap-3">
			<Button type="button" variant="outline" onclick={() => picker?.click()}>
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
			onchange={(e) => (files = [...(e.currentTarget.files ?? [])])}
		/>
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

	{#if source !== 'image'}
		<p class="text-muted-foreground">
			Yōkify detects the rest (image, install, build and run) and shows it on the Build tab before
			the first deploy finishes.
		</p>
	{/if}
	<div class="flex gap-2">
		<Button type="submit" disabled={creating}>{creating ? 'Deploying…' : 'Deploy'}</Button>
		<Button variant="outline" href="/">Cancel</Button>
	</div>
</form>
