<script>
  /**
   * The row of presets at the top of the panel "Appearance" (PRESET-1): save the look under a name, apply a saved or a built-in one at
   * once, rename, delete, "as it was" (one step back), copy a code, save a file, import a code or a file with a preview. The rules of
   * what a preset may hold are in look/presets.js; the stores are in stores/presets.js.
   */
  import { t, tr } from '../../i18n/index.js';
  import Button from '../../components/ui/Button.svelte';
  import IconButton from '../../components/ui/IconButton.svelte';
  import Input from '../../components/ui/Input.svelte';
  import Textarea from '../../components/ui/Textarea.svelte';
  import { copy } from '../../api.js';
  import { ask } from '../../stores/dialog.js';
  import { toast } from '../../stores/toast.js';
  import { OWN_MAX } from '../../look/presets.js';
  import {
    ownPresets, canUndo, BUILTIN, applyOwn, applyBuiltin, applyPreset, undoApply, saveCurrent, saveImported, renamePreset, deletePreset,
    codeOf, importCode, fileTextOf, importFile,
  } from '../../stores/presets.js';

  let mode = ''; // '' | 'save' | 'import'
  let name = '';
  let renaming = ''; // id of the preset whose name is being edited
  let renameTo = '';
  let codeText = '';
  let imported = null; // { preset, source, blobs? } the preview of an import
  let importError = '';
  let fileEl;
  let busy = false;

  $: full = $ownPresets.length >= OWN_MAX;

  const fail = (e) => toast({ kind: 'error', message: tr('look.preset.error') + (e && e.message ? ': ' + e.message : '') });

  async function run(fn) {
    if (busy) return;
    busy = true;
    try { await fn(); } catch (e) { fail(e); } finally { busy = false; }
  }

  function toggle(m) {
    mode = mode === m ? '' : m;
    name = '';
    codeText = '';
    imported = null;
    importError = '';
  }

  const save = () => run(async () => {
    await saveCurrent(name);
    toast({ kind: 'success', message: tr('look.preset.saved') });
    toggle('');
  });

  const apply = (fn) => run(async () => { await fn(); });

  function startRename(e) { renaming = e.id; renameTo = e.preset.name; }
  function endRename(ok) {
    if (ok && renameTo.trim()) renamePreset(renaming, renameTo);
    renaming = '';
  }

  async function remove(e) {
    if (!(await ask({ message: tr('look.preset.deleteAsk', { name: e.preset.name }), confirm: tr('common.delete'), danger: true }))) return;
    await run(() => deletePreset(e.id));
  }

  const copyCode = (preset) => run(async () => {
    const ok = await copy(await codeOf(preset));
    toast({ kind: ok ? 'success' : 'error', message: tr(ok ? 'look.preset.codeCopied' : 'look.preset.error') });
  });

  const saveFile = (e) => run(async () => {
    const text = await fileTextOf(e);
    const a = document.createElement('a');
    const url = URL.createObjectURL(new Blob([text], { type: 'application/json' }));
    a.href = url;
    a.download = e.preset.name.replace(/[^\p{L}\p{N} _-]+/gu, '').trim().slice(0, 40) + '.efpreset';
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 2000);
  });

  async function readCode() {
    importError = '';
    imported = null;
    try { imported = { preset: await importCode(codeText), source: async () => null, blobs: {} }; } catch (e) { importError = e.message; }
  }
  async function pickedFile(e) {
    const f = e.currentTarget.files && e.currentTarget.files[0];
    e.currentTarget.value = '';
    if (!f) return;
    importError = '';
    imported = null;
    try { imported = await importFile(f); } catch (err) { importError = err.message; }
  }

  const applyImported = () => run(async () => { await applyPreset(imported.preset, imported.source); toggle(''); });
  const keepImported = () => run(async () => { await saveImported(imported); toast({ kind: 'success', message: tr('look.preset.saved') }); toggle(''); });

  $: { codeText; imported = null; importError = ''; }

  const skinName = (id) => (id === 'default' ? tr('look.preset.noSkin') : tr('look.skin.' + id));
</script>

<section class="presets" aria-label={$t('look.preset.title')}>
  <div class="top">
    <h3>{$t('look.preset.title')}</h3>
    <span class="grow"></span>
    <Button size="sm" variant="ghost" disabled={full || busy} pressed={mode === 'save'} on:click={() => toggle('save')}>{$t('look.preset.saveAs')}</Button>
    <Button size="sm" variant="ghost" disabled={!$canUndo || busy} on:click={() => run(undoApply)}>{$t('look.preset.undo')}</Button>
    <Button size="sm" variant="ghost" icon="upload" pressed={mode === 'import'} on:click={() => toggle('import')}>{$t('look.preset.import')}</Button>
  </div>

  {#if mode === 'save'}
    <form class="inline" on:submit|preventDefault={save}>
      <Input size="sm" label={$t('look.preset.name')} bind:value={name} placeholder={$t('look.preset.namePh')} />
      <Button size="sm" variant="primary" type="submit" disabled={busy}>{$t('common.save')}</Button>
    </form>
    {#if full}<p class="small muted">{$t('look.preset.full', { n: OWN_MAX })}</p>{/if}
  {/if}

  {#if mode === 'import'}
    <div class="imp">
      <Textarea rows={2} label={$t('look.preset.code')} bind:value={codeText} />
      <div class="row">
        <Button size="sm" disabled={!codeText.trim() || busy} on:click={readCode}>{$t('look.preset.preview')}</Button>
        <Button size="sm" variant="ghost" icon="file" on:click={() => fileEl.click()}>{$t('look.preset.pickFile')}</Button>
        <input bind:this={fileEl} type="file" accept=".efpreset,application/json" hidden on:change={pickedFile} />
      </div>
      {#if importError}<p class="small err" role="alert">{$t('look.preset.bad')}: {importError}</p>{/if}
      {#if imported}
        <div class="card" role="group" aria-label={$t('look.preset.preview')}>
          <b>{imported.preset.name}</b>
          <span class="small muted">{skinName(imported.preset.look.skin)}{imported.preset.look.accent ? ' · ' + imported.preset.look.accent : ''}</span>
          <div class="row">
            <Button size="sm" variant="primary" disabled={busy} on:click={applyImported}>{$t('look.preset.apply')}</Button>
            <Button size="sm" disabled={full || busy} on:click={keepImported}>{$t('common.save')}</Button>
          </div>
        </div>
      {/if}
    </div>
  {/if}

  <ul class="list" aria-label={$t('look.preset.builtin')}>
    {#each BUILTIN as b (b.id)}
      <li><button type="button" class="chip" disabled={busy} title={$t('look.preset.applyHint')} on:click={() => apply(() => applyBuiltin(b))}>{$t('look.preset.b.' + b.id)}</button></li>
    {/each}
  </ul>

  {#if $ownPresets.length}
    <ul class="own" aria-label={$t('look.preset.own')}>
      {#each $ownPresets as e (e.id)}
        <li>
          {#if renaming === e.id}
            <form class="inline" on:submit|preventDefault={() => endRename(true)}>
              <Input size="sm" label={$t('look.preset.name')} bind:value={renameTo} />
              <Button size="sm" variant="primary" type="submit">{$t('common.save')}</Button>
              <Button size="sm" variant="ghost" on:click={() => endRename(false)}>{$t('common.cancel')}</Button>
            </form>
          {:else}
            <button type="button" class="nm" disabled={busy} title={$t('look.preset.applyHint')} on:click={() => apply(() => applyOwn(e))}>
              <span class="n">{e.preset.name}</span><span class="small muted">{skinName(e.preset.look.skin)}</span>
            </button>
            <IconButton icon="edit" size="sm" label={$t('look.preset.rename')} on:click={() => startRename(e)} />
            <IconButton icon="copy" size="sm" label={$t('look.preset.copyCode')} on:click={() => copyCode(e.preset)} />
            <IconButton icon="download" size="sm" label={$t('look.preset.saveFile')} on:click={() => saveFile(e)} />
            <IconButton icon="trash" size="sm" variant="danger" label={$t('common.delete')} on:click={() => remove(e)} />
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  .presets { display: flex; flex-direction: column; gap: var(--sp-2); padding-bottom: var(--sp-3); border-bottom: 1px solid var(--border); margin-bottom: var(--sp-3); }
  .top { display: flex; align-items: center; gap: var(--sp-1); flex-wrap: wrap; }
  h3 { font-size: var(--fs-xs); font-weight: var(--fw-medium); color: var(--muted); text-transform: uppercase; letter-spacing: 0.04em; }
  .inline { display: flex; align-items: flex-end; gap: var(--sp-2); }
  .inline :global(.ui-field) { flex: 1; min-width: 0; }
  .imp { display: flex; flex-direction: column; gap: var(--sp-2); }
  .row { display: flex; gap: var(--sp-2); flex-wrap: wrap; }
  .card { display: flex; flex-direction: column; gap: 4px; padding: var(--sp-2); border: 1px solid var(--border); border-radius: var(--r-lg); background: var(--surface-2); }
  .err { color: var(--danger-fg, var(--danger)); }
  .list { display: flex; gap: var(--sp-1); flex-wrap: wrap; list-style: none; margin: 0; padding: 0; }
  .chip { padding: 4px 10px; border-radius: var(--r-pill); border: 1px solid var(--border); background: var(--surface-2); color: var(--text); font-size: var(--fs-xs); }
  .chip:hover:not(:disabled) { border-color: var(--accent); }
  .own { display: flex; flex-direction: column; gap: 2px; list-style: none; margin: 0; padding: 0; }
  .own li { display: flex; align-items: center; gap: 2px; }
  .nm { flex: 1; min-width: 0; display: flex; flex-direction: column; align-items: flex-start; padding: 4px 8px; border: 1px solid transparent; border-radius: var(--r-md); background: transparent; color: var(--text); text-align: left; }
  .nm:hover:not(:disabled) { background: var(--hover); }
  .n { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: var(--fs-sm); }
</style>
