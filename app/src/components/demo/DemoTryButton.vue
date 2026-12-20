<script setup lang="ts">
/** "Try the demo": creates the demo agent project with sample data and opens the chat demo. */
import { Sparkles } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import { useCreateDemoAgent } from "@/composables/useDemoAgent";

const { create, pending } = useCreateDemoAgent();
</script>

<template>
  <Button
    variant="ghost"
    size="sm"
    class="border-gradient-brand [--gradient-fill:var(--card)]"
    data-testid="demo-agent-create"
    :disabled="pending"
    @click="create"
  >
    <Sparkles />{{ pending ? "Creating the demo…" : "Try the demo" }}
  </Button>
</template>
