<script lang="ts">
	import { invalidate } from '$app/navigation';
	import { toast } from 'svelte-sonner';
	import { api } from '#lib/api.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Breadcrumb from '#lib/components/ui/breadcrumb/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import PageHeader from '#lib/components/page-header.svelte';
	import StatusDot from '#lib/components/status-dot.svelte';
	import LogView from '#lib/components/log-view.svelte';
	import { origin, commitUrl } from '#lib/deployments.js';

	// deployment, its log lines and error come from +page.ts (GET /api/deployments/{id}).
	let { data } = $props();
	const d = $derived(data.deployment);

	// While it builds, read it again every second to follow its output.
	$effect(() => {
		if (d?.result !== 'Building') return;
		const timer = setInterval(() => invalidate('app:deployment'), 1000);
		return () => clearInterval(timer);
	});

	// Cancel stops the deploy; the old version keeps serving. Until the
	// deployment shows the result, the button stays busy.
	let canceling = $state(false);
	$effect(() => {
		if (d?.result !== 'Building') canceling = false;
	});
	async function cancel() {
		if (!d) return;
		canceling = true;
		try {
			await api(fetch, `/deployments/${d.id}/cancel`, { method: 'POST' });
			await invalidate('app:deployment');
		} catch (e) {
			canceling = false;
			toast.error((e as Error).message);
			await invalidate('app:deployment');
		}
	}

	// Follow the newest line like a terminal, unless the reader scrolled up.
	let logBox = $state<HTMLElement>();
	let atEnd = true;
	function onScroll(e: Event) {
		const el = e.target as HTMLElement;
		atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < 32;
	}
	$effect(() => {
		void data.lines;
		const el = logBox?.querySelector('[role=log]');
		if (el && atEnd) el.scrollTop = el.scrollHeight;
	});
</script>

<PageHeader>
	{#snippet title()}
		<Breadcrumb.Root>
			<Breadcrumb.List class="type-heading">
				<Breadcrumb.Item>
					<Breadcrumb.Link href="/deployments" class="text-muted-foreground">
						Deployments
					</Breadcrumb.Link>
				</Breadcrumb.Item>
				<Breadcrumb.Separator>/</Breadcrumb.Separator>
				<Breadcrumb.Item>
					<Breadcrumb.Page class="font-semibold">
						{d ? `${d.fn} #${d.id}` : 'Not found'}
					</Breadcrumb.Page>
				</Breadcrumb.Item>
			</Breadcrumb.List>
		</Breadcrumb.Root>
	{/snippet}
	{#snippet actions()}
		{#if d}
			{#if d.result === 'Building'}
				<Button
					variant="outline"
					disabled={canceling}
					title="Stops the deploy. The running version keeps serving."
					onclick={cancel}
				>
					{canceling ? 'Canceling…' : 'Cancel deploy'}
				</Button>
			{/if}
			<Button variant="outline" href="/functions/{d.fn}">Open function</Button>
		{/if}
	{/snippet}
</PageHeader>

{#if d}
	<section class="flex min-w-0 flex-col gap-4 p-6">
		<div class="flex flex-wrap items-center gap-x-6 gap-y-2">
			<StatusDot status={d.result} />
			<span class="text-muted-foreground capitalize">{origin(d)}</span>
			{#if d.commit}
				<span>
					{#if commitUrl(d)}
						<a
							href={commitUrl(d)}
							target="_blank"
							rel="noreferrer"
							class="type-mono underline-offset-4 hover:underline"
						>
							{d.commit.slice(0, 7)}
						</a>
					{:else}
						<span class="type-mono">{d.commit.slice(0, 7)}</span>
					{/if}
					<span class="text-muted-foreground">{d.commitMessage}</span>
				</span>
			{:else if d.image}<span class="type-mono text-muted-foreground">{d.image}</span>{/if}
			<span class="text-muted-foreground">{d.when} · {d.duration}</span>
		</div>
		{#if data.lines.length}
			<!-- Scroll events don't bubble, so this listens while they go down. -->
			<div bind:this={logBox} onscrollcapture={onScroll}>
				<LogView lines={data.lines} wrap class="max-h-[70vh]" />
			</div>
		{:else}
			<p class="text-muted-foreground">
				{d.result === 'Building' ? 'Waiting for output…' : 'No output was saved.'}
			</p>
		{/if}
	</section>
{:else}
	<Empty.Root class="m-6 border">
		<Empty.Header>
			<Empty.Title class="type-heading">Can't show this deployment</Empty.Title>
			<Empty.Description>{data.error}</Empty.Description>
		</Empty.Header>
		<Empty.Content>
			<Button variant="outline" href="/deployments">Back to deployments</Button>
		</Empty.Content>
	</Empty.Root>
{/if}
