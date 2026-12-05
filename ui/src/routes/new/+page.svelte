<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import BuildSettings from '#lib/components/build-settings.svelte';
	import EnvEditor from '#lib/components/env-editor.svelte';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import * as Breadcrumb from '#lib/components/ui/breadcrumb/index.js';
	import PageHeader from '#lib/components/page-header.svelte';
	import { goto } from '$app/navigation';
	import { api } from '#lib/api.js';
	import { buildFolder, folderForm } from '#lib/folder.js';
	import {
		deployRepository,
		detectRepository,
		getBranches,
		getGitHub,
		getRepositories,
		getRepository,
		repoFromText,
		type RepoDetection,
		type Repository
	} from '#lib/github.js';
	import { envProblem, toApiEnv, type EnvRow } from '#lib/env.js';
	import LogView from '#lib/components/log-view.svelte';
	import type { LogLine, Plan } from '#lib/types.js';
	import FolderOpen from '@lucide/svelte/icons/folder-open';

	type Detection = { containerfile: string; detected: boolean; plan: Plan };

	let repo = $state('');
	let files = $state<File[]>([]);
	let picker = $state<HTMLInputElement>();
	let name = $state('');
	let port = $state('');
	let image = $state('');
	let source = $state('image');
	let creating = $state(false);
	let branch = $state('');
	let envRows = $state<EnvRow[]>([]);

	// What Yōkipack found in the chosen repository's branch.
	let gitDetection = $state<RepoDetection | null>(null);
	let gitPlan = $state<Plan | null>(null);
	let checking = $state(false);
	let checkError = $state('');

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

	// The repositories New function can deploy, loaded the first time Git is chosen.
	type Repos =
		| { kind: 'loading' }
		| { kind: 'unconnected' }
		| { kind: 'failed'; message: string }
		| { kind: 'ready'; list: Repository[]; manageUrl?: string };
	let repos = $state<Repos | null>(null);
	let autoName = ''; // the name filled in from the repository, replaced when another is chosen

	$effect(() => {
		if (source !== 'git' || repos) return;
		repos = { kind: 'loading' };
		void loadRepos();
	});

	async function loadRepos() {
		try {
			const gh = await getGitHub(fetch);
			repos = gh.connected
				? { kind: 'ready', list: await getRepositories(fetch), manageUrl: gh.manageUrl }
				: { kind: 'unconnected' };
		} catch (e) {
			repos = { kind: 'failed', message: (e as Error).message };
		}
	}

	// The chosen repository's branches, its default branch first. When they
	// can't be listed, the branch is typed instead.
	type Branches =
		{ kind: 'loading' } | { kind: 'failed'; message: string } | { kind: 'ready'; list: string[] };
	let branches = $state<Branches | null>(null);
	let branchSeq = 0; // the newest repository's list wins
	async function loadBranches(r: Repository) {
		const seq = ++branchSeq;
		branches = { kind: 'loading' };
		try {
			const list = await getBranches(fetch, r.fullName);
			if (seq !== branchSeq) return;
			const rest = list.filter((b) => b !== r.defaultBranch);
			branches = {
				kind: 'ready',
				list: rest.length < list.length ? [r.defaultBranch, ...rest] : list
			};
		} catch (e) {
			if (seq === branchSeq) branches = { kind: 'failed', message: (e as Error).message };
		}
	}

	function pickBranch(b: string) {
		branch = b;
		void checkRepo();
	}

	// Any public repository can be typed in, also without the GitHub App. It's
	// the last entry of the list, or the only way in when there is no list.
	const OTHER = 'other:'; // the list entry for a typed repository; no real name has a colon
	let otherChosen = $state(false);
	const typingRepo = $derived(
		otherChosen || repos?.kind === 'unconnected' || repos?.kind === 'failed'
	);
	let otherText = $state('');
	type Lookup =
		{ kind: 'idle' } | { kind: 'looking'; repo: string } | { kind: 'failed'; message: string };
	let lookup = $state<Lookup>({ kind: 'idle' });
	let lookupSeq = 0; // the newest lookup wins

	function useRepo(r: Repository) {
		repo = r.fullName;
		branch = r.defaultBranch;
		void loadBranches(r);
		if (!name.trim() || name === autoName) name = autoName = slug(r.fullName.split('/')[1] ?? '');
		void checkRepo(r.fullName);
	}

	function forgetRepo() {
		repo = branch = '';
		branchSeq++;
		branches = null;
		void checkRepo('');
	}

	async function lookUpRepo() {
		const fullName = repoFromText(otherText);
		// Enter and then leaving the field both ask; once is enough.
		if (fullName && fullName.toLowerCase() === repo.toLowerCase() && lookup.kind === 'idle') return;
		const seq = ++lookupSeq;
		forgetRepo();
		if (!otherText.trim()) {
			lookup = { kind: 'idle' };
			return;
		}
		if (!fullName) {
			lookup = { kind: 'failed', message: 'Write it as owner/name, or paste its GitHub link.' };
			return;
		}
		lookup = { kind: 'looking', repo: fullName };
		try {
			const r = await getRepository(fetch, fullName);
			if (seq !== lookupSeq) return;
			lookup = { kind: 'idle' };
			useRepo(r);
		} catch (e) {
			if (seq === lookupSeq) lookup = { kind: 'failed', message: (e as Error).message };
		}
	}

	function pickRepo(value: string) {
		lookupSeq++;
		lookup = { kind: 'idle' };
		if (value === OTHER) {
			otherChosen = true;
			if (otherText.trim()) void lookUpRepo();
			else forgetRepo();
			return;
		}
		otherChosen = false;
		const r = repos?.kind === 'ready' ? repos.list.find((x) => x.fullName === value) : undefined;
		if (r) useRepo(r);
	}

	let checkSeq = 0; // a newer check wins over an older one still on its way
	let checkingFor = $state('');
	async function checkRepo(repoName = repo) {
		if (!repoName || !branch.trim()) {
			checkSeq++;
			checking = false;
			checkError = '';
			gitDetection = gitPlan = null;
			return;
		}
		const seq = ++checkSeq;
		checkingFor = `${repoName} · ${branch.trim()}`;
		checking = true;
		checkError = '';
		gitDetection = gitPlan = null;
		try {
			const d = await detectRepository(fetch, repoName, branch.trim());
			if (seq !== checkSeq) return;
			gitDetection = d;
			gitPlan = d.containerfile ? null : { ...d.plan };
		} catch (e) {
			if (seq === checkSeq) checkError = (e as Error).message;
		} finally {
			if (seq === checkSeq) checking = false;
		}
	}
	const portDetected = '';
	const yokipackPort = '8080'; // Yōkipack's default when no port is given

	const folder = $derived(files[0]?.webkitRelativePath.split('/')[0] ?? '');

	const sources = [
		{ v: 'image', t: 'Container image', d: 'Any image from Docker Hub or another registry.' },
		{ v: 'git', t: 'Git repository', d: 'A GitHub repository, built from its newest commit.' },
		{ v: 'folder', t: 'Folder on this machine', d: 'Same as yokify deploy ./path.' }
	];

	function slug(s: string) {
		return s
			.toLowerCase()
			.replace(/[^a-z0-9]+/g, '-')
			.replace(/^-+|-+$/g, '');
	}

	async function pick(list: FileList | null) {
		files = [...(list ?? [])];
		detection = plan = null;
		if (!files.length) return;
		detecting = true;
		try {
			detection = await api<Detection>(fetch, '/yokipack/detect', {
				method: 'POST',
				body: folderForm(files)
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
	const buildEnv = $derived(envRows.some((r) => r.name.trim() !== ''));
	let renders = 0;
	$effect(() => {
		if (!plan || detection?.containerfile) return;
		const body = JSON.stringify({
			plan,
			port: Number(port) || 0,
			buildEnv
		});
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
		const req = {
			image: image.trim(),
			name: name.trim(),
			ports: containerPort ? [{ HostIP: '127.0.0.1', ContainerPort: containerPort }] : [],
			start: true
		};
		// Without variables, env is left out so the saved ones are kept, as in the other deploys.
		return api<{ Id: string }>(fetch, '/containers', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(
				envRows.some((r) => r.name.trim()) ? { ...req, ...toApiEnv(envRows) } : req
			)
		});
	}

	async function fromFolder(fnName: string) {
		const body = folderForm(files);
		body.append('name', fnName);
		if (port) body.append('port', port);
		if (!detection?.containerfile) body.append('plan', JSON.stringify(plan));
		if (envRows.some((r) => r.name.trim())) {
			const { env, secrets } = toApiEnv(envRows);
			body.append('env', JSON.stringify(env));
			body.append('secrets', JSON.stringify(secrets));
		}
		buildLog = [];
		addLog('info', 'Uploading the folder');
		const id = await buildFolder(fetch, body, (line) => addLog('info', line));
		return { Id: id };
	}

	async function fromGit(fnName: string) {
		buildLog = [];
		addLog('info', `Deploying ${repo} · ${branch.trim()}`);
		const req = {
			repo,
			branch: branch.trim(),
			name: fnName,
			port: Number(port || yokipackPort),
			plan: gitPlan ?? undefined
		};
		const id = await deployRepository(
			fetch,
			envRows.some((r) => r.name.trim()) ? { ...req, ...toApiEnv(envRows) } : req,
			(line) => addLog('info', line)
		);
		return { Id: id };
	}

	async function deploy(e: SubmitEvent) {
		e.preventDefault();
		if (source === 'git' && (!repo || !branch.trim())) {
			toast.error('Choose a repository and a branch first.');
			return;
		}
		if (source === 'git') {
			if (checking) {
				toast.error('Wait for the repository check to finish.');
				return;
			}
			if (gitPlan && (!gitPlan.Image.trim() || !gitPlan.Run.trim())) {
				toast.error('Enter at least the image and the run command.');
				return;
			}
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
		const problem = envProblem(envRows);
		if (problem) {
			toast.error(problem);
			return;
		}
		const fnName =
			name.trim() ||
			(source === 'folder' ? slug(folder) : source === 'git' ? slug(repo.split('/')[1] ?? '') : '');
		creating = true;
		try {
			const res =
				source === 'folder'
					? await fromFolder(fnName)
					: source === 'git'
						? await fromGit(fnName)
						: await fromImage();
			toast(`Deployed ${fnName || image.trim()}`);
			await goto(`/functions/${fnName || res.Id.slice(0, 12)}`);
		} catch (err) {
			const message = (err as Error).message;
			if (source !== 'image') addLog('error', message);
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
			{#if repos?.kind === 'unconnected'}
				<p class="text-muted-foreground">
					Deploy any public GitHub repository. To deploy your private ones too,
					<a href="/settings#git" class="text-foreground underline underline-offset-4">
						connect GitHub in Settings
					</a>.
				</p>
			{:else if repos?.kind === 'failed'}
				<p class="text-muted-foreground">
					Can't list your repositories: {repos.message} You can still deploy a public one.
				</p>
			{/if}
			{#if repos}
				<div class="grid gap-4 sm:grid-cols-[minmax(0,1fr)_160px]">
					<div class="flex flex-col gap-2">
						<Label for={typingRepo ? 'other-repo' : 'repo'}>Repository</Label>
						{#if repos.kind === 'loading' || repos.kind === 'ready'}
							<Select.Root
								type="single"
								value={otherChosen ? OTHER : repo}
								onValueChange={pickRepo}
							>
								<Select.Trigger
									id="repo"
									class="w-full"
									aria-label={typingRepo ? 'Repository list' : undefined}
									disabled={repos.kind !== 'ready'}
								>
									{otherChosen
										? 'Another public repository'
										: repo ||
											(repos.kind !== 'ready' ? 'Loading repositories…' : 'Choose a repository')}
								</Select.Trigger>
								<Select.Content>
									{#if repos.kind === 'ready'}
										{#each repos.list as r (r.fullName)}
											<Select.Item value={r.fullName}>{r.fullName}</Select.Item>
										{/each}
										{#if repos.list.length}
											<Select.Separator />
										{/if}
										<Select.Item value={OTHER}>Another public repository…</Select.Item>
									{/if}
								</Select.Content>
							</Select.Root>
						{/if}
						{#if typingRepo}
							<Input
								id="other-repo"
								class="type-mono"
								placeholder="owner/name or its GitHub link"
								aria-invalid={lookup.kind === 'failed' ? 'true' : undefined}
								aria-describedby="other-repo-note"
								bind:value={otherText}
								onchange={lookUpRepo}
								onkeydown={(e) => {
									// Enter looks the repository up rather than deploying it.
									if (e.key !== 'Enter') return;
									e.preventDefault();
									void lookUpRepo();
								}}
							/>
							<span id="other-repo-note" class="type-label" role="status">
								{#if lookup.kind === 'looking'}
									Looking up {lookup.repo}…
								{:else if lookup.kind === 'failed'}
									{lookup.message}
								{:else}
									Any public repository on GitHub.
								{/if}
							</span>
						{:else if repos.kind === 'ready' && repos.manageUrl}
							<span class="type-label">
								Missing one?
								<a
									href={repos.manageUrl}
									target="_blank"
									rel="noreferrer"
									class="underline underline-offset-4"
								>
									Change the app's repository access
								</a>
							</span>
						{/if}
					</div>
					<div class="flex flex-col gap-2">
						<Label for="branch">Branch</Label>
						{#if branches?.kind === 'failed'}
							<Input
								id="branch"
								class="type-mono"
								bind:value={branch}
								onchange={() => checkRepo()}
							/>
							<span class="type-label">
								Can't list the branches: {branches.message} Type the branch instead.
							</span>
						{:else}
							<Select.Root type="single" value={branch} onValueChange={pickBranch}>
								<Select.Trigger
									id="branch"
									class="type-mono w-full"
									disabled={branches?.kind !== 'ready' || !branches.list.length}
								>
									<span class="truncate">
										{!branches
											? '—'
											: branches.kind === 'loading'
												? 'Loading…'
												: branches.list.length
													? branch
													: 'No branches yet'}
									</span>
								</Select.Trigger>
								<Select.Content>
									{#if branches?.kind === 'ready'}
										{#each branches.list as b (b)}
											<Select.Item value={b} class="type-mono">{b}</Select.Item>
										{/each}
									{/if}
								</Select.Content>
							</Select.Root>
						{/if}
					</div>
				</div>
				<p class={['type-label', !checking && 'sr-only']} role="status">
					{#if checking}Checking {checkingFor}…{/if}
				</p>
				{#if checkError}
					<div class="flex items-center justify-between gap-3 rounded-lg border p-4">
						<p class="text-muted-foreground">{checkError}</p>
						<Button type="button" variant="ghost" size="sm" onclick={() => checkRepo()}>
							Try again
						</Button>
					</div>
				{:else if gitDetection?.containerfile}
					<p class="text-muted-foreground">
						Built with the repository's own {gitDetection.containerfile}. Its newest commit is
						<span class="type-mono">{gitDetection.commit.slice(0, 7)}</span>
						{gitDetection.commitMessage}.
					</p>
				{:else if gitPlan && gitDetection}
					<BuildSettings
						bind:plan={gitPlan}
						detected={gitDetection.detected ? gitDetection.plan : null}
					/>
				{/if}
			{/if}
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
				<BuildSettings bind:plan detected={detection.detected ? detection.plan : null} />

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
				<Input
					id="port"
					class="type-mono"
					inputmode="numeric"
					pattern="[0-9]*"
					placeholder={source === 'git' ? yokipackPort : ''}
					bind:value={port}
				/>
				<span class="type-label">The port the app listens on.</span>
			</div>
		</div>

		<section class="flex flex-col gap-2">
			<h2 class="type-heading">Environment variables</h2>
			<p class="max-w-[60ch] text-muted-foreground">
				Passed to the build as a .env file and to the container. Secrets stay hidden in Yōkify.
			</p>
			<EnvEditor bind:rows={envRows} />
		</section>

		{#if source === 'git'}
			<p class="text-muted-foreground">
				Yōkify downloads the branch's newest commit and builds it with the repository's own
				Containerfile or Dockerfile, or with the build settings above.
			</p>
		{/if}
		<div class="flex gap-2">
			<Button type="submit" disabled={creating || detecting}>
				{creating ? (source === 'image' ? 'Deploying…' : 'Building…') : 'Deploy'}
			</Button>
			<Button variant="outline" href="/">Cancel</Button>
		</div>
	</form>
	{#if source !== 'image'}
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
