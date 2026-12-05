<script lang="ts">
	import type { Snippet } from 'svelte';
	import * as Card from '#lib/components/ui/card/index.js';
	import logo from '#lib/assets/yokify.svg';

	// The frame of the first-launch and sign-in pages, which have no sidebar.
	let { title, description, children }: { title: string; description: string; children: Snippet } =
		$props();
</script>

<main class="flex min-h-svh flex-col items-center justify-center gap-6 p-6">
	<div class="flex items-center gap-2">
		<img src={logo} alt="" width="28" height="28" class="size-7" />
		<span class="wordmark text-xl leading-none text-foreground">Yōkify</span>
	</div>
	<Card.Root class="w-full max-w-sm">
		<Card.Header>
			<Card.Title><h1 class="type-heading">{title}</h1></Card.Title>
			<Card.Description>{description}</Card.Description>
		</Card.Header>
		<Card.Content>
			{@render children()}
		</Card.Content>
	</Card.Root>
</main>
