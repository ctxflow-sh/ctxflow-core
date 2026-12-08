import {
  GEN_AI_CONVERSATION_ID,
  PIPELINE_ID,
  PIPELINE_NAME,
  PIPELINE_PARENT_ID,
  SESSION_ID,
  STEP_NAME,
  USER_ID,
} from "../semconv/generated";
import { CONVERSATION_TITLE, titleOf } from "../semconv";
import { boundKey } from "../normalize/keys";
import type { Attributes } from "../normalize/types";
import {
  attemptOf,
  boundName,
  firstNonEmpty,
  nonEmpty,
} from "../normalize/values";

/** Association keys of OpenLLMetry (Traceloop), stamped on every span of the context. */
const TRACELOOP_SESSION_ID = "traceloop.association.properties.session_id";
const TRACELOOP_USER_ID = "traceloop.association.properties.user_id";
const ENDUSER_ID = "enduser.id";

/** The mark columns of `span` a single span declares on itself. `null`: the span does not say. */
export interface SpanMarks {
  conversationKey: string | null;
  conversationTitle: string | null;
  endUserRef: string | null;
  pipelineRef: string | null;
  pipelineName: string | null;
  pipelineParentRef: string | null;
  stepName: string | null;
  stepAttempt: number | null;
}

/**
 * Reads the marks of one span straight from its own attributes, whatever dialect it speaks (a span
 * no adapter selects, such as a Langfuse or Traceloop span with only `session.id`, still carries
 * them). Pure: no other span, no state, no arrival order.
 *
 * Precedence inside a column (first non-empty wins):
 * - conversation: `gen_ai.conversation.id`, `session.id`, Traceloop `session_id`;
 * - end user: `user.id`, `enduser.id`, Traceloop `user_id`;
 * - the pipeline run is `ctxflow.pipeline.id`; a parent equal to the run itself is no parent;
 * - step: `ctxflow.step.name` and a whole `ctxflow.step.attempt` from 1.
 * - keys are bounded with `boundKey`, names with `boundName`, as the adapters do.
 *
 * The caller merges with the adapters: the value an adapter selected for the span wins, and these
 * marks fill what it left empty. Both read the same keys, so they differ only where an adapter
 * does not run (or, for the step name, falls back to the span name).
 */
export function readSpanMarks(attributes: Attributes): SpanMarks {
  const pipelineRef = nonEmpty(attributes.string(PIPELINE_ID));
  const parent = nonEmpty(attributes.string(PIPELINE_PARENT_ID));
  const conversation = firstNonEmpty(
    attributes.string(GEN_AI_CONVERSATION_ID),
    attributes.string(SESSION_ID),
    attributes.string(TRACELOOP_SESSION_ID),
  );
  const endUser = firstNonEmpty(
    attributes.string(USER_ID),
    attributes.string(ENDUSER_ID),
    attributes.string(TRACELOOP_USER_ID),
  );
  const pipelineName = nonEmpty(attributes.string(PIPELINE_NAME));
  const stepName = nonEmpty(attributes.string(STEP_NAME));
  // Keys are bounded as the adapters bound them (`boundKey`); the parent is compared with the run first.
  return {
    conversationKey: conversation === undefined ? null : boundKey(conversation),
    conversationTitle: titleOf(attributes.string(CONVERSATION_TITLE)) ?? null,
    endUserRef: endUser === undefined ? null : boundKey(endUser),
    pipelineRef: pipelineRef === undefined ? null : boundKey(pipelineRef),
    pipelineName:
      pipelineRef === undefined || pipelineName === undefined
        ? null
        : boundName(pipelineName),
    pipelineParentRef:
      pipelineRef === undefined ||
      parent === undefined ||
      parent === pipelineRef
        ? null
        : boundKey(parent),
    stepName: stepName === undefined ? null : boundName(stepName),
    stepAttempt: attemptOf(attributes).attempt ?? null,
  };
}
