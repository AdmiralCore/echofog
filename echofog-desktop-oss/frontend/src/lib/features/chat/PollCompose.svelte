<script>
  import { createEventDispatcher } from 'svelte';
  import { t } from '../../i18n/index.js';
  import Icon from '../../components/ui/Icon.svelte';
  import { MAX_QUESTION, MAX_OPTION, MIN_OPTIONS, MAX_OPTIONS, pollOf } from '../../polls.js';

  /** The form of a new poll (docs/protocol/v2/polls.md): a question, 2..10 answers, one choice or several. */
  export let busy = false;
  export let error = '';

  const dispatch = createEventDispatcher();
  let question = '';
  let options = ['', ''];
  let multi = false;

  $: poll = pollOf({ question, options, multi });

  function add() {
    if (options.length < MAX_OPTIONS) options = [...options, ''];
  }
  function drop(i) {
    if (options.length > MIN_OPTIONS) options = options.filter((_, k) => k !== i);
  }
  function submit() {
    if (poll && !busy) dispatch('send', poll);
  }
</script>

<div class="poll-compose" role="group" aria-label={$t('chats.poll.new')}>
  <div class="head">
    <b>{$t('chats.poll.new')}</b>
    <button type="button" class="icon tiny" title={$t('common.cancel')} aria-label={$t('common.cancel')} on:click={() => dispatch('close')}><Icon name="close" size={14} stroke={2.2} /></button>
  </div>
  <input class="q" type="text" maxlength={MAX_QUESTION} placeholder={$t('chats.poll.question')} aria-label={$t('chats.poll.question')} bind:value={question} />
  {#each options as _, i (i)}
    <div class="row">
      <input type="text" maxlength={MAX_OPTION} placeholder={$t('chats.poll.option', { n: i + 1 })} aria-label={$t('chats.poll.option', { n: i + 1 })} bind:value={options[i]} />
      {#if options.length > MIN_OPTIONS}
        <button type="button" class="icon tiny" title={$t('chats.poll.remove')} aria-label={$t('chats.poll.remove')} on:click={() => drop(i)}><Icon name="close" size={13} stroke={2.2} /></button>
      {/if}
    </div>
  {/each}
  {#if options.length < MAX_OPTIONS}
    <button type="button" class="add" on:click={add}>+ {$t('chats.poll.add')}</button>
  {/if}
  <label class="multi"><input type="checkbox" bind:checked={multi} /> {$t('chats.poll.multi')}</label>
  <p class="small faint">{$t('chats.poll.hint')}</p>
  {#if error}<p class="small error" role="alert">{error}</p>{/if}
  <button type="button" class="primary" disabled={!poll || busy} on:click={submit}>{$t('chats.poll.create')}</button>
</div>

<style>
  .poll-compose { display: flex; flex-direction: column; gap: 6px; padding: 10px; margin-bottom: 6px; border: 1px solid var(--border); border-radius: var(--r-md); background: var(--surface, transparent); }
  .head { display: flex; align-items: center; justify-content: space-between; }
  .row { display: flex; gap: 4px; align-items: center; }
  .row input { flex: 1; min-width: 0; }
  .add { align-self: flex-start; background: none; border: none; color: var(--accent-fg); cursor: pointer; padding: 2px 0; }
  .multi { display: flex; gap: 6px; align-items: center; font-size: 0.9em; }
  .primary { align-self: flex-end; }
</style>
