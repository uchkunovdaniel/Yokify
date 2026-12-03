<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Breadcrumb from '#lib/components/ui/breadcrumb/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import PageHeader from '#lib/components/page-header.svelte';
	import StatusDot from '#lib/components/status-dot.svelte';
	import LogView from '#lib/components/log-view.svelte';

	// deployment, its log lines and error come from +page.ts (GET /api/deployments/{id}).
	let { data } = $props();
	const d = $derived(data.deployment);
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
			<Button variant="outline" href="/functions/{d.fn}">Open function</Button>
		{/if}
	{/snippet}
</PageHeader>

{#if d}
	<section class="flex min-w-0 flex-col gap-4 p-6">
		<div class="flex flex-wrap items-center gap-x-6 gap-y-2">
			<StatusDot status={d.result} />
			<span class="text-muted-foreground capitalize">{d.source}</span>
			{#if d.image}<span class="type-mono text-muted-foreground">{d.image}</span>{/if}
			<span class="text-muted-foreground">{d.when} · {d.duration}</span>
		</div>
		{#if data.lines.length}
			<LogView lines={data.lines} wrap class="max-h-[70vh]" />
		{:else}
			<p class="text-muted-foreground">
				{d.result === 'Building'
					? 'Still building. Reload to see the output.'
					: 'No output was saved.'}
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
