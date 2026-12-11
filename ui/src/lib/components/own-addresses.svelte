<script lang="ts">
	import { invalidate } from '$app/navigation';
	import { toast } from 'svelte-sonner';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import XIcon from '@lucide/svelte/icons/x';
	import { setHostnames, type HostLink } from '#lib/publish.js';

	interface Props {
		name: string; // the function
		saved: string[]; // its own addresses, as saved
		links: HostLink[]; // each saved address's link or error, while public
		cloudflare: boolean; // whether Cloudflare Tunnel serves public links now
	}
	let { name, saved, links, cloudflare }: Props = $props();

	// The list being edited: it follows the saved one, and goes back to it after a save.
	let rows = $derived([...saved]);
	let saving = $state(false);
	const changed = $derived(rows.join('\n') !== saved.join('\n'));
	const linkOf = (row: string) =>
		links.find((l) => l.host === row.trim().toLowerCase().replace(/\.$/, ''));

	async function save() {
		saving = true;
		try {
			const res = await setHostnames(fetch, name, rows.map((r) => r.trim()).filter(Boolean));
			await invalidate('app:containers');
			toast(
				res.hostnames.length ? `Saved ${name}’s own addresses` : `${name} has no own addresses`
			);
		} catch (e) {
			toast.error((e as Error).message);
		} finally {
			saving = false;
		}
	}
</script>

<div>
	<Label class="type-heading">Your own addresses</Label>
	<p class="mt-1 max-w-[52ch] text-muted-foreground">
		Other addresses that open this function, such as shop.com, on any domain your Cloudflare token
		can see. Its link keeps working too.
	</p>
	{#if !cloudflare}
		<p class="type-label mt-1">Own addresses need Cloudflare Tunnel.</p>
	{/if}
	{#if rows.length}
		<ul class="mt-2 flex flex-col gap-2">
			{#each rows as row, i (i)}
				{@const link = linkOf(row)}
				<li>
					<div class="flex items-center gap-2">
						<Input
							aria-label="Address {i + 1}"
							class="type-mono max-w-xs"
							placeholder="shop.com"
							value={row}
							oninput={(e) => {
								const value = e.currentTarget.value;
								rows = rows.map((r, j) => (j === i ? value : r));
							}}
						/>
						<Button
							variant="ghost"
							size="icon-sm"
							aria-label="Remove {row || 'this address'}"
							onclick={() => (rows = rows.filter((_, j) => j !== i))}
						>
							<XIcon />
						</Button>
					</div>
					{#if link?.url}
						<a
							target="_blank"
							rel="noreferrer"
							href={link.url}
							class="type-mono text-teal underline-offset-4 hover:underline"
						>
							{link.url}
						</a>
					{/if}
					{#if link?.error}<p class="type-label mt-1 text-destructive">{link.error}</p>{/if}
				</li>
			{/each}
		</ul>
	{/if}
	<div class="mt-2 flex gap-2">
		<Button variant="outline" size="sm" onclick={() => (rows = [...rows, ''])}>
			<PlusIcon />Add
		</Button>
		{#if changed}
			<Button size="sm" disabled={saving} onclick={save}>Save addresses</Button>
		{/if}
	</div>
</div>
