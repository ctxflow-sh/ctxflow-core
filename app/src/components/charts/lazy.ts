/** The charts, loaded with their library the first time one is on screen. */
import { defineAsyncComponent } from "vue";
import ChartLoadError from "./ChartLoadError.vue";
import ChartPlaceholder from "./ChartPlaceholder.vue";

/** The placeholder takes the props of the chart it stands for. */
const whileLoading = { loadingComponent: ChartPlaceholder, delay: 0 };

// A failed load resolves to the error block: a rejected loader would reach the
// error handler of the whole page.

export const LineBandChart = defineAsyncComponent({
  ...whileLoading,
  loader: () =>
    import("./LineBandChart.vue").then(
      (module) => module.default,
      () => ChartLoadError,
    ),
});

export const StackedBarChart = defineAsyncComponent({
  ...whileLoading,
  loader: () =>
    import("./StackedBarChart.vue").then(
      (module) => module.default,
      () => ChartLoadError,
    ),
});
