<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import PageHeader from '#lib/components/page-header.svelte';
	import StatusDot from '#lib/components/status-dot.svelte';

	// deployments and error come from +page.ts (GET /api/deployments).
	let { data } = $props();
</script>

<PageHeader>
	{#snippet title()}
		<h1 class="type-heading">Deployments</h1>
	{/snippet}
</PageHeader>

<!-- Columns drop out as the room for the table shrinks, so Build log stays in view. -->
<section class="@container p-6">
	<Table.Root>
		<Table.Header>
			<Table.Row class="hover:bg-transparent">
				<Table.Head class="type-label">Result</Table.Head>
				<Table.Head class="type-label">Function</Table.Head>
				<Table.Head class="type-label hidden @2xl:table-cell">Source</Table.Head>
				<Table.Head class="type-label hidden @3xl:table-cell">Image</Table.Head>
				<Table.Head class="type-label">When</Table.Head>
				<Table.Head class="type-label hidden text-right @md:table-cell">Duration</Table.Head>
				<Table.Head><span class="sr-only">Actions</span></Table.Head>
			</Table.Row>
		</Table.Header>
		<Table.Body>
			{#each data.deployments as d (d.id)}
				<Table.Row class="h-11">
					<Table.Cell><StatusDot status={d.result} /></Table.Cell>
					<Table.Cell>
						<a href="/functions/{d.fn}" class="font-medium underline-offset-4 hover:underline">
							{d.fn}
						</a>
					</Table.Cell>
					<Table.Cell class="hidden text-muted-foreground capitalize @2xl:table-cell">
						{d.source}
					</Table.Cell>
					<Table.Cell class="hidden max-w-80 truncate @3xl:table-cell">
						<span class="type-mono text-muted-foreground">{d.image || '—'}</span>
					</Table.Cell>
					<Table.Cell class="text-muted-foreground">{d.when}</Table.Cell>
					<Table.Cell class="hidden text-right @md:table-cell">{d.duration}</Table.Cell>
					<Table.Cell class="text-right">
						<Button variant="ghost" size="sm" href="/deployments/{d.id}">Build log</Button>
					</Table.Cell>
				</Table.Row>
			{:else}
				<Table.Row>
					<Table.Cell colspan={7} class="text-muted-foreground">
						{data.error ? `Can't reach the deployments: ${data.error}` : 'No deployments yet.'}
					</Table.Cell>
				</Table.Row>
			{/each}
		</Table.Body>
	</Table.Root>
</section>
