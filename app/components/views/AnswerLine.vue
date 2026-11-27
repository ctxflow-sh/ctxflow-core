<script setup lang="ts">
/**
 * The answer in one line (M2): tokens and how many scored chunks overlap it, with one segment
 * per chunk. The method, the threshold and the caveat live in the (i). The model shows only
 * when it is known.
 */
import { Bot, ChevronRight } from "@lucide/vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import TextBlock from "@/components/views/TextBlock.vue";
import type { TurnDetail } from "#shared/agent-read";
import type { TextValue } from "#shared/turn-text";
import type { TextsOf } from "@/lib/turn-text";

const props = defineProps<{
  turn: TurnDetail;
  /** Chunks the turn retrieved: when more than the scored ones, the line says "scored". */
  retrieved: number;
  /** Prompt and answer text (ADR-014), behind the "Text" toggle; absent where text is not shown. */
  texts?: TextsOf<{ prompt: TextValue; answer: TextValue }>;
}>();

const showText = ref(false);
const textId = useId();

const usage = computed(() => props.turn.usage);
const items = computed(() => props.turn.usage?.items ?? []);
const used = computed(() => items.value.filter((i) => i.used).length);
const provisional = computed(
  () =>
    props.turn.usage !== null &&
    props.turn.usage.assessments > 0 &&
    !props.turn.usage.complete,
);
const fmt = new Intl.NumberFormat("en-GB");
</script>

<template>
  <div class="rounded-lg border border-border bg-card" data-testid="answer">
    <div
      class="flex flex-wrap items-center gap-x-4 gap-y-2 px-3 py-2.5 sm:px-4"
      data-testid="answer-line"
    >
      <span class="inline-flex items-center gap-2 font-medium">
        <Bot class="size-4 text-muted-foreground" aria-hidden="true" />Answer
      </span>
      <span
        v-if="turn.tokensOut !== null"
        class="text-sm text-muted-foreground tabular-nums"
        data-testid="answer-tokens"
        >{{ fmt.format(turn.tokensOut) }} tokens</span
      >
      <span
        v-if="usage !== null && !usage.complete"
        class="text-sm text-muted-foreground"
        data-testid="answer-usage-incomplete"
        >Usage scoring incomplete</span
      >
      <span
        v-else-if="items.length > 0"
        class="inline-flex items-center gap-2 text-sm tabular-nums"
        data-testid="answer-usage"
      >
        <span class="flex w-16 gap-0.5" aria-hidden="true">
          <span
            v-for="i in items"
            :key="i.ref"
            :class="[
              'h-1.5 flex-1 rounded-full',
              i.used ? 'bg-success' : 'bg-muted-foreground/30',
            ]"
          />
        </span>
        {{ used }} of {{ items.length }}
        {{ retrieved > items.length ? "scored chunks" : "chunks" }} used
      </span>
      <span class="ml-auto inline-flex items-center gap-2">
        <button
          v-if="texts"
          type="button"
          class="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:bg-accent/40"
          :aria-expanded="showText"
          :aria-controls="textId"
          data-testid="answer-text-toggle"
          @click="showText = !showText"
        >
          Text<ChevronRight
            :class="[
              'size-4 transition-transform',
              showText ? 'rotate-90' : '',
            ]"
            aria-hidden="true"
          />
        </button>
        <span
          v-if="turn.model"
          class="hidden text-sm text-muted-foreground sm:inline"
          >{{ turn.model }}</span
        >
        <InfoPopover label="the answer" testid="answer-info">
          <p v-if="turn.usage">
            "Used" means the chunk text overlaps the answer (3-word
            sequences<template
              v-if="
                turn.usage?.threshold !== null &&
                turn.usage?.threshold !== undefined
              "
              >, threshold {{ turn.usage.threshold }}</template
            >). "Not used" is a hint, not proof.
          </p>
          <p v-if="provisional" class="text-warning">
            The assessment is incomplete: the verdicts may change.
          </p>
          <p class="text-muted-foreground tabular-nums">
            <template v-if="turn.tokensIn !== null"
              >{{ fmt.format(turn.tokensIn) }} tokens in.
            </template>
            <template v-if="turn.model">Model {{ turn.model }}. </template>
            <template v-if="turn.usage"
              >Method
              <code class="font-mono text-xs">{{
                turn.usage.method
              }}</code>.</template
            >
          </p>
        </InfoPopover>
      </span>
    </div>
    <div
      v-if="texts && showText"
      :id="textId"
      class="flex flex-col gap-3 border-t border-dashed border-border bg-muted/30 px-3 py-3 text-sm sm:px-4"
      data-testid="answer-text"
    >
      <TextBlock
        label="Prompt"
        :value="
          texts.values === undefined || texts.values === null
            ? texts.values
            : texts.values.prompt
        "
        :store-text="texts.settings.storeText"
        :retention-days="texts.settings.retentionDays"
        testid="prompt-text"
      />
      <TextBlock
        label="Answer"
        :value="
          texts.values === undefined || texts.values === null
            ? texts.values
            : texts.values.answer
        "
        :store-text="texts.settings.storeText"
        :retention-days="texts.settings.retentionDays"
        testid="answer-text-value"
      />
    </div>
  </div>
</template>
