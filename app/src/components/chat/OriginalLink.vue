<script setup lang="ts">
/** Under a text taken out of a longer stored value: offers that value in the panel. */
import { Button } from "@/components/ui/button";

defineProps<{
  /** `original-<text>`, as the panel knows it. */
  what: string;
  /** Which text of which answer, for those who do not see where the button is. */
  of: string;
}>();
defineEmits<{ open: [] }>();
</script>

<template>
  <Button
    variant="link"
    size="sm"
    class="h-auto min-h-7 w-fit self-start p-0 text-xs font-normal text-muted-foreground max-md:min-h-9"
    :aria-label="`Show original: ${of}`"
    :data-chip="what"
    data-testid="chat-original"
    @click.stop="$emit('open')"
    >Show original</Button
  >
</template>
