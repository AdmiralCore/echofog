<script>
    // The editor of the pose set (MSG-AVA-1): up to six pictures, the viewer switches, and the groups the set is used in.
    // A picture is checked here before it is sent, and again by the node and by every member who receives it.
    import { onMount } from 'svelte';
    import Toggle from '../ui/Toggle.svelte';
    import Button from '../ui/Button.svelte';
    import { liveAvatarsOn, avatarOverStream, avatarSets, publishPoses, loadAvatarSets } from '../../stores/avatarlive.js';
    import { selfId } from '../../stores/peers.store.js';
    import { checkFile, imageHeader, MAX_POSES } from '../../avatarlive.js';
    import { t } from '../../i18n/index.js';

    const KEY = 'echofog.avatarLive.draft';
    const app = () => window.go?.main?.App || {};

    let poses = Array(MAX_POSES).fill(''); // base64 of the pictures
    let groups = [];
    let chosen = {};
    let note = '';
    let busy = false;

    onMount(async () => {
        try {
            const d = JSON.parse(localStorage.getItem(KEY) || '[]');
            if (Array.isArray(d) && d.length <= MAX_POSES) poses = [...d, ...Array(MAX_POSES - d.length).fill('')].map((x) => (typeof x === 'string' ? x : ''));
        } catch (_) { /* no draft */ }
        try {
            groups = ((await app().ListGroups?.()) || []).filter((g) => g && g.id);
            chosen = Object.fromEntries(groups.map((g) => [g.id, true]));
        } catch (_) { groups = []; }
    });

    const keep = () => { try { localStorage.setItem(KEY, JSON.stringify(poses)); } catch (_) { /* private mode */ } };
    const dataUrl = (b64) => {
        const bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
        return `data:${imageHeader(bytes)?.mime || 'image/png'};base64,${b64}`;
    };

    function toBase64(bytes) {
        let s = '';
        for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
        return btoa(s);
    }

    async function pick(slot, e) {
        const f = e.target.files?.[0];
        e.target.value = '';
        if (!f) return;
        const bytes = new Uint8Array(await f.arrayBuffer());
        const why = checkFile(bytes);
        if (why) { note = $t(why === 'big' ? 'avatarLive.tooBig' : 'avatarLive.bad'); return; }
        poses[slot] = toBase64(bytes);
        poses = poses;
        note = '';
        keep();
    }

    function drop(slot) {
        poses[slot] = '';
        poses = poses;
        keep();
    }

    async function apply() {
        if (!poses[0]) { note = $t('avatarLive.needFirst'); return; }
        const ids = groups.filter((g) => chosen[g.id]).map((g) => g.id);
        busy = true;
        // what each group holds now, so that only a changed picture is sent
        await Promise.all(ids.map((g) => loadAvatarSets(g, app())));
        const current = Object.fromEntries(ids.map((g) => [g, ($avatarSets[g]?.[$selfId]?.poses || []).map((d) => d.slice(d.indexOf(',') + 1))]));
        const { failed } = await publishPoses(app(), ids, poses, current);
        busy = false;
        const n = ids.length - failed.length;
        note = failed.length ? $t('avatarLive.failed', { n: failed.length, message: failed[0].message }) : $t('avatarLive.saved', { n });
    }
</script>

<div class="stack">
    <Toggle label={$t('avatarLive.switch')} hint={$t('avatarLive.switchHint')} bind:checked={$liveAvatarsOn} />
    <Toggle label={$t('avatarLive.overStream')} hint={$t('avatarLive.overStreamHint')} bind:checked={$avatarOverStream} />

    <div class="slots">
        {#each poses as p, i}
            <div class="slot">
                <div class="thumb">
                    {#if p}<img src={dataUrl(p)} alt={$t(`avatarLive.slot.${i}`)} />{/if}
                </div>
                <span class="small muted">{$t(`avatarLive.slot.${i}`)}</span>
                <label class="pick small">
                    <input type="file" accept="image/png,image/webp" on:change={(e) => pick(i, e)} />
                    {$t('avatarLive.add')}
                </label>
                {#if p}<button class="link-btn small" on:click={() => drop(i)}>{$t('avatarLive.remove')}</button>{/if}
            </div>
        {/each}
    </div>

    {#if groups.length}
        <div class="row wrap">
            <span class="small muted">{$t('avatarLive.groups')}</span>
            {#each groups as g}
                <label class="small chk"><input type="checkbox" bind:checked={chosen[g.id]} /> {g.title || g.id}</label>
            {/each}
        </div>
    {:else}
        <p class="small muted">{$t('avatarLive.noGroups')}</p>
    {/if}

    <div class="row">
        <Button size="sm" disabled={busy || !groups.length} on:click={apply}>{$t('avatarLive.apply')}</Button>
        {#if note}<span class="small muted" role="status">{note}</span>{/if}
    </div>
</div>

<style>
    .slots { display: grid; grid-template-columns: repeat(auto-fill, minmax(96px, 1fr)); gap: 12px; }
    .slot { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; }
    .thumb { width: 72px; height: 72px; border-radius: var(--r-md); background: var(--surface-2); border: 1px dashed var(--border); display: flex; align-items: center; justify-content: center; overflow: hidden; }
    .thumb img { width: 100%; height: 100%; object-fit: contain; }
    .pick { cursor: pointer; color: var(--accent); }
    .pick input { display: none; }
    .chk { display: inline-flex; align-items: center; gap: 4px; }
</style>
