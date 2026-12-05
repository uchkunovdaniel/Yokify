<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import { envName, type EnvRow } from '#lib/env.js';

	// reveal reads a saved secret's value; without it a saved secret can't be shown.
	let {
		rows = $bindable(),
		reveal
	}: { rows: EnvRow[]; reveal?: (name: string) => Promise<string> } = $props();

	let shown = $state<Record<number, boolean>>({});

	// When the page replaces the rows (a re-seed), the shown flags no longer match them.
	let seen = rows;
	$effect.pre(() => {
		if (rows !== seen) {
			seen = rows;
			shown = {};
		}
	});

	async function show(i: number) {
		const row = rows[i];
		if (row.saved && reveal) {
			try {
				row.value = await reveal(row.savedAs ?? row.name.trim());
				row.saved = false;
			} catch {
				return;
			}
		}
		shown[i] = true;
	}

	function remove(i: number) {
		rows.splice(i, 1);
		// Row positions moved up, so the shown flags move with them.
		const next: Record<number, boolean> = {};
		for (const k of Object.keys(shown)) {
			const n = Number(k);
			if (n < i) next[n] = shown[n];
			else if (n > i) next[n - 1] = shown[n];
		}
		shown = next;
	}

	const invalid = (name: string) => !!name.trim() && !envName.test(name.trim());
</script>

<div class="flex flex-col gap-3">
	{#if rows.length}
		<Table.Root>
			<Table.Header>
				<Table.Row>
					<Table.Head>Name</Table.Head>
					<Table.Head>Value</Table.Head>
					<Table.Head>Secret</Table.Head>
					<Table.Head></Table.Head>
				</Table.Row>
			</Table.Header>
			<Table.Body>
				{#each rows as row, i (i)}
					<Table.Row>
						<Table.Cell>
							<Input
								class="type-mono h-7"
								aria-label="Name of variable {i + 1}"
								aria-invalid={invalid(row.name) ? 'true' : undefined}
								bind:value={row.name}
							/>
						</Table.Cell>
						<Table.Cell>
							<div class="flex items-center gap-2">
								<Input
									class="type-mono h-7"
									aria-label="Value of {row.name.trim() || 'variable ' + (i + 1)}"
									type={row.secret && !shown[i] ? 'password' : 'text'}
									placeholder={row.saved ? 'Saved' : ''}
									bind:value={row.value}
									oninput={() => {
										// What is typed replaces the saved value.
										row.saved = false;
									}}
								/>
								{#if row.saved && reveal}
									<Button type="button" variant="ghost" size="sm" onclick={() => show(i)}>
										Show
									</Button>
								{/if}
							</div>
						</Table.Cell>
						<Table.Cell>
							<Switch
								aria-label="Secret: {row.name.trim() || 'variable ' + (i + 1)}"
								bind:checked={row.secret}
								onCheckedChange={(on) => {
									if (!on) shown[i] = false;
								}}
							/>
						</Table.Cell>
						<Table.Cell>
							<Button
								type="button"
								variant="ghost"
								size="sm"
								aria-label="Remove {row.name.trim() || 'variable ' + (i + 1)}"
								onclick={() => remove(i)}
							>
								Remove
							</Button>
						</Table.Cell>
					</Table.Row>
				{/each}
			</Table.Body>
		</Table.Root>
	{/if}
	<div>
		<Button
			type="button"
			variant="outline"
			size="sm"
			onclick={() => rows.push({ name: '', value: '', secret: false })}
		>
			Add variable
		</Button>
	</div>
</div>
