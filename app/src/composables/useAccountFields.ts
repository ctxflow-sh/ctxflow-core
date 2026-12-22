import { computed, ref, watch, type Ref } from "vue";
import { emailError, requiredError } from "@/lib/validation";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH } from "#shared/instance";

/** The ids of the fields `validate` focuses when one is invalid. */
interface FieldIds {
  name: string;
  email: string;
  password: string;
}

/**
 * The name, email and password fields of an account form, with the flags that show their inline error after a
 * submit (each clears when the user types in its field again), the password length rule, the terms warning (cleared
 * once `accepted`) and the `creating` flag (set on submit, cleared when `pending` ends).
 */
export function useAccountFields(
  accepted: Ref<boolean>,
  pending: () => boolean,
  initialEmail = "",
) {
  const name = ref("");
  const email = ref(initialEmail);
  const password = ref("");
  const nameInvalid = ref(false);
  const emailInvalid = ref(false);
  const passwordInvalid = ref(false);
  watch(name, () => (nameInvalid.value = false));
  watch(email, () => (emailInvalid.value = false));
  watch(password, () => (passwordInvalid.value = false));

  const passwordLengthError = computed(() =>
    password.value.length >= PASSWORD_MIN_LENGTH &&
    password.value.length <= PASSWORD_MAX_LENGTH
      ? null
      : `Use ${PASSWORD_MIN_LENGTH} to ${PASSWORD_MAX_LENGTH} characters.`,
  );

  const termsWarning = ref(false);
  watch(accepted, (value) => {
    if (value) termsWarning.value = false;
  });
  const creating = ref(false);
  watch(pending, (value) => {
    if (!value) creating.value = false;
  });

  /** True when the fields are valid (the password only when `withPassword`); otherwise shows the first error and focuses it. */
  function validate(ids: FieldIds, withPassword: boolean): boolean {
    if (requiredError(name.value.trim(), "your name") !== null) {
      nameInvalid.value = true;
      focusId(ids.name);
    } else if (emailError(email.value.trim()) !== null) {
      emailInvalid.value = true;
      focusId(ids.email);
    } else if (withPassword && passwordLengthError.value !== null) {
      passwordInvalid.value = true;
      focusId(ids.password);
    } else {
      return true;
    }
    return false;
  }

  return {
    termsWarning,
    creating,
    validate,
    name,
    email,
    password,
    nameInvalid,
    emailInvalid,
    passwordInvalid,
    passwordLengthError,
  };
}

/** Moves the focus to the element with `id`. */
export function focusId(id: string): void {
  document.getElementById(id)?.focus();
}
