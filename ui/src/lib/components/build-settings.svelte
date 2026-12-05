<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import type { Plan } from '#lib/types.js';

	// detected is null when Yōkipack doesn't know the project. description
	// replaces the sentence under the heading.
	let {
		plan = $bindable(),
		detected,
		description
	}: { plan: Plan; detected: Plan | null; description?: string } = $props();

	const fields = [
		{ key: 'Image', label: 'Image' },
		{ key: 'Install', label: 'Install' },
		{ key: 'Build', label: 'Build' },
		{ key: 'Run', label: 'Run' }
	] as const;
</script>

<section class="flex flex-col">
	<h2 class="type-heading">Build settings</h2>
	<p class="mt-1 mb-3 max-w-[60ch] text-muted-foreground">
		{description ??
			(detected
				? "Yōkipack's suggestions for this project. Change anything that's off."
				: "Yōkipack doesn't know this kind of project yet. Enter at least the image and the run command.")}
	</p>
	{#each fields as f (f.key)}
		<div class="grid grid-cols-[96px_minmax(0,1fr)_72px] items-center gap-3 border-b py-2.5">
			<Label for="plan-{f.key}">{f.label}</Label>
			<Input id="plan-{f.key}" class="type-mono h-7" bind:value={plan[f.key]} />
			{#if !detected}
				<span></span>
			{:else if plan[f.key] === detected[f.key]}
				<Badge class="bg-teal-tint text-teal">Detected</Badge>
			{:else}
				<span class="type-label">Edited</span>
			{/if}
		</div>
	{/each}
	{#if detected}
		<div class="mt-3">
			<Button
				type="button"
				variant="outline"
				size="sm"
				onclick={() => detected && (plan = { ...detected })}
			>
				Reset to detected
			</Button>
		</div>
	{/if}
</section>
