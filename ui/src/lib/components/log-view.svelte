<script lang="ts">
	import type { LogLine } from '#lib/types.js';

	// A log well: surface background, mono 12/18, time in ink-3. Status colour only on the level.
	let {
		lines,
		wrap = false,
		class: className = ''
	}: { lines: LogLine[]; wrap?: boolean; class?: string } = $props();

	const levelClass = { info: 'text-ink-3', warn: 'text-building', error: 'text-failed' };
</script>

<div
	class="type-mono overflow-auto rounded-lg border bg-surface px-3.5 py-3 {className}"
	role="log"
	aria-live="polite"
>
	{#each lines as l, i (i)}
		<div class="flex gap-4 {wrap ? 'whitespace-pre-wrap' : 'whitespace-pre'}">
			{#if l.t}<time class="shrink-0 text-ink-3">{l.t}</time>{/if}
			<span class="w-10 shrink-0 uppercase {levelClass[l.level]}">{l.level}</span>
			<span
				class={[
					l.level === 'error' ? 'text-failed' : 'text-foreground',
					wrap && 'min-w-0 wrap-anywhere'
				]}
			>
				{l.text}
			</span>
		</div>
	{/each}
</div>
