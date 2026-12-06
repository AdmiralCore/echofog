<script>
  import { t } from '../../i18n/index.js';
  import { me } from '../../stores/session.js';
  import { votePoll, closePoll } from '../../stores/chats.js';
  import { pollBars, nextChoices, canVote } from '../../polls.js';
  import { useChat } from './context.js';

  /** A poll in the history: the question, a bar per answer with its share, and who voted how (the votes are open). */
  export let m;

  const { nameOf } = useChat();
  let who = false;
  let busy = false;

  $: poll = m.poll;
  $: bars = pollBars(poll);
  $: open = canVote(m);
  $: voters = poll?.voters || 0;

  async function press(i) {
    if (!open || busy) return;
    busy = true;
    await votePoll(m.id, nextChoices(poll, i));
    busy = false;
  }
  const nameFor = (id) => (id === $me.id ? $t('chats.You') : $nameOf(id));
</script>

{#if poll}
  <div class="poll" class:closed={poll.closed}>
    <div class="q">{poll.question}</div>
    <ul class="bars" role={poll.multi ? 'group' : 'radiogroup'} aria-label={poll.question}>
      {#each bars as b (b.index)}
        <li>
          <button type="button" class="opt" class:mine={b.mine} disabled={!open || busy}
            role={poll.multi ? 'checkbox' : 'radio'} aria-checked={b.mine} on:click|stopPropagation={() => press(b.index)}>
            <span class="fill" style={`width:${b.pct}%`} aria-hidden="true"></span>
            <span class="label">{b.mine ? '✓ ' : ''}{b.text}</span>
            <span class="num">{b.count} · {b.pct}%</span>
          </button>
          {#if who}
            <div class="by small faint">{b.by.length ? b.by.map(nameFor).join(', ') : $t('chats.poll.nobody')}</div>
          {/if}
        </li>
      {/each}
    </ul>
    <div class="foot small faint">
      <span>{$t('chats.poll.votes', { n: voters })}{poll.closed ? ' · ' + $t('chats.poll.closed') : ''}</span>
      <button type="button" class="link" aria-expanded={who} on:click|stopPropagation={() => (who = !who)}>{who ? $t('chats.poll.hide') : $t('chats.poll.who')}</button>
      {#if m.mine && !poll.closed && !m.deleted}
        <button type="button" class="link" on:click|stopPropagation={() => closePoll(m.id)}>{$t('chats.poll.close')}</button>
      {/if}
    </div>
  </div>
{/if}

<style>
  .poll { display: flex; flex-direction: column; gap: 6px; min-width: min(260px, 100%); }
  .q { font-weight: 600; overflow-wrap: anywhere; }
  .bars { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 4px; }
  .opt { position: relative; display: flex; justify-content: space-between; gap: 8px; width: 100%; padding: 6px 8px; text-align: left; border: 1px solid var(--border); border-radius: var(--r-md); background: transparent; color: inherit; overflow: hidden; cursor: pointer; }
  .opt:disabled { cursor: default; }
  .opt.mine { border-color: var(--accent-fg); }
  .fill { position: absolute; inset: 0 auto 0 0; background: var(--accent-soft); transition: width 200ms ease; }
  .label, .num { position: relative; }
  .label { overflow-wrap: anywhere; }
  .num { white-space: nowrap; opacity: 0.8; }
  .by { padding: 2px 8px; overflow-wrap: anywhere; }
  .foot { display: flex; flex-wrap: wrap; gap: 4px 10px; align-items: center; }
  .link { background: none; border: none; padding: 0; color: var(--accent-fg); cursor: pointer; font: inherit; }
  @media (prefers-reduced-motion: reduce) { .fill { transition: none; } }
</style>
