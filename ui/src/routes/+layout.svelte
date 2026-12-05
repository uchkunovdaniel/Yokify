<script lang="ts">
	import './layout.css';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { Toaster } from '#lib/components/ui/sonner/index.js';
	import * as Tooltip from '#lib/components/ui/tooltip/index.js';
	import AppSidebar from '#lib/components/app-sidebar.svelte';
	import { ModeWatcher } from 'mode-watcher';
	import logo from '#lib/assets/yokify.svg';
	import { page } from '$app/state';
	import { authPages } from '#lib/auth-pages.js';

	let { children } = $props();

	// Setup and sign-in stand alone, without the sidebar.
	const bare = $derived(authPages.includes(page.url.pathname));
</script>

<ModeWatcher defaultMode="dark" />

<svelte:head>
	<link rel="icon" href={logo} />
	<title>Yōkify</title>
</svelte:head>

<Tooltip.Provider delayDuration={150}>
	{#if bare}
		{@render children()}
	{:else}
		<Sidebar.Provider>
			<AppSidebar />
			<Sidebar.Inset class="min-w-0">
				{@render children()}
			</Sidebar.Inset>
		</Sidebar.Provider>
	{/if}
</Tooltip.Provider>
<Toaster position="bottom-right" />
