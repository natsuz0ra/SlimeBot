<script setup lang="ts">
import { computed, nextTick, ref, useId } from 'vue'
import { ChevronLeft, ChevronRight, CircleHelp } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'

import type { RuntimeQuestionItem } from '@/stores/chatSessionReducer'

interface Answer {
  questionId: string
  selectedOption: number
  customAnswer: string
}

const props = defineProps<{
  questions: RuntimeQuestionItem[]
  toolCallId: string
}>()

const emit = defineEmits<{
  submit: [toolCallId: string, answers: string]
  cancel: [toolCallId: string]
}>()

const { t } = useI18n()
const step = ref<'questions' | 'confirm'>('questions')
const currentIndex = ref(0)
const groupId = useId()
const customInputRef = ref<HTMLInputElement | null>(null)
const answers = ref<Answer[]>(props.questions.map(q => ({
  questionId: q.id, selectedOption: -2, customAnswer: '',
})))

const currentQuestion = computed(() => props.questions[currentIndex.value] ?? props.questions[0])
const currentAnswer = computed(() => answers.value[currentIndex.value])
const hasMultiple = computed(() => props.questions.length > 1)
const isLastQuestion = computed(() => currentIndex.value >= props.questions.length - 1)

function isQuestionAnswered(index: number): boolean {
  const a = answers.value[index]
  if (!a) return false
  if (a.selectedOption >= 0) return true
  return a.selectedOption === -1 && a.customAnswer.trim().length > 0
}

const answeredCount = computed(() =>
  answers.value.reduce((count, _, index) => count + (isQuestionAnswered(index) ? 1 : 0), 0),
)

const currentAnswered = computed(() => isQuestionAnswered(currentIndex.value))
const allAnswered = computed(() => answers.value.length > 0 && answers.value.every((_, index) => isQuestionAnswered(index)))

function selectOption(qIndex: number, optionIndex: number) {
  const prev = answers.value[qIndex]
  if (!prev) return
  answers.value[qIndex] = { questionId: prev.questionId, selectedOption: optionIndex, customAnswer: '' }
  if (qIndex < props.questions.length - 1) {
    currentIndex.value = qIndex + 1
  }
}

function selectCustom(qIndex: number) {
  const prev = answers.value[qIndex]
  if (!prev) return
  answers.value[qIndex] = {
    questionId: prev.questionId,
    selectedOption: -1,
    customAnswer: prev.selectedOption === -1 ? prev.customAnswer : '',
  }
  void nextTick(() => customInputRef.value?.focus({ preventScroll: true }))
}

function updateCustomInput(qIndex: number, value: string) {
  const prev = answers.value[qIndex]
  if (!prev) return
  answers.value[qIndex] = { questionId: prev.questionId, selectedOption: prev.selectedOption, customAnswer: value }
}

function onCustomInputEnter(event: KeyboardEvent) {
  if (event.isComposing || !currentAnswered.value) return
  event.preventDefault()
  if (!isLastQuestion.value) {
    currentIndex.value += 1
  } else if (allAnswered.value) {
    step.value = 'confirm'
  }
}

function getDisplayAnswer(qIndex: number): string {
  const a = answers.value[qIndex]
  if (!a) return ''
  if (a.selectedOption >= 0) return props.questions[qIndex]?.options[a.selectedOption] ?? ''
  return a.customAnswer.trim()
}

function goToQuestion(index: number) {
  if (index < 0 || index >= props.questions.length) return
  currentIndex.value = index
}

function goToConfirm() {
  if (!allAnswered.value) return
  step.value = 'confirm'
}

function goNext() {
  if (!isLastQuestion.value) {
    if (!currentAnswered.value) return
    currentIndex.value += 1
    return
  }
  if (!allAnswered.value) {
    const firstUnanswered = answers.value.findIndex((_, index) => !isQuestionAnswered(index))
    if (firstUnanswered >= 0) currentIndex.value = firstUnanswered
    return
  }
  step.value = 'confirm'
}

function goBack() {
  step.value = 'questions'
}

function handleSubmit() {
  emit('submit', props.toolCallId, JSON.stringify(answers.value))
}

function handleCancel() {
  emit('cancel', props.toolCallId)
}
</script>

<template>
  <aside class="approval-dock qa-dock" :data-pending-tool-call-id="toolCallId" :aria-label="t('qaTitle')">
    <div class="qa-header">
      <span class="approval-chip"><CircleHelp :size="13" aria-hidden="true" />{{ t('qaTitle') }}</span>
      <span class="qa-progress-text">
        <template v-if="step === 'confirm'">{{ t('qaConfirmTitle') }}</template>
        <template v-else-if="hasMultiple">{{ t('qaAnsweredProgress', { answered: answeredCount, total: questions.length }) }}</template>
        <template v-else>{{ t('qaStepQuestions') }}</template>
      </span>
      <template v-if="step === 'questions' && hasMultiple">
        <div class="qa-dots" role="tablist" :aria-label="t('qaStepQuestions')">
          <button
            v-for="(q, index) in questions"
            :key="q.id"
            type="button"
            class="qa-dot"
            :class="{
              'qa-dot--active': index === currentIndex,
              'qa-dot--answered': index !== currentIndex && isQuestionAnswered(index),
            }"
            :aria-label="`${index + 1}. ${q.question}`"
            :aria-selected="index === currentIndex"
            @click="goToQuestion(index)"
          />
        </div>
        <div class="qa-pager">
          <button
            type="button"
            class="qa-pager-btn"
            :aria-label="t('qaPrevQuestion')"
            :disabled="currentIndex === 0"
            @click="goToQuestion(currentIndex - 1)"
          >
            <ChevronLeft :size="13" aria-hidden="true" />
          </button>
          <span class="qa-pager-count">{{ currentIndex + 1 }} / {{ questions.length }}</span>
          <button
            type="button"
            class="qa-pager-btn"
            :aria-label="t('qaNextQuestion')"
            :disabled="isLastQuestion"
            @click="goToQuestion(currentIndex + 1)"
          >
            <ChevronRight :size="13" aria-hidden="true" />
          </button>
        </div>
      </template>
    </div>

    <div v-if="step === 'questions' && currentQuestion" :key="currentQuestion.id" class="qa-stage">
      <h4 class="qa-question-title">
        <span v-if="hasMultiple" class="qa-question-index">{{ currentIndex + 1 }}.</span>{{ currentQuestion.question }}
      </h4>
      <div class="qa-options">
        <label
          v-for="(opt, oi) in currentQuestion.options"
          :key="oi"
          class="qa-option"
          :class="{ 'qa-option--selected': currentAnswer?.selectedOption === oi }"
        >
          <input
            type="radio"
            :name="groupId + '-' + currentIndex"
            :checked="currentAnswer?.selectedOption === oi"
            @change="selectOption(currentIndex, oi)"
          />
          <span class="qa-option-radio" aria-hidden="true" />
          <span class="qa-option-content">
            <span class="qa-option-text">{{ opt }}</span>
            <span v-if="currentQuestion.option_descriptions?.[oi]" class="qa-option-desc">
              {{ currentQuestion.option_descriptions[oi] }}
            </span>
          </span>
        </label>

        <label
          class="qa-option"
          :class="{ 'qa-option--selected': currentAnswer?.selectedOption === -1 }"
        >
          <input
            type="radio"
            :name="groupId + '-' + currentIndex"
            :checked="currentAnswer?.selectedOption === -1"
            @change="selectCustom(currentIndex)"
          />
          <span class="qa-option-radio" aria-hidden="true" />
          <span class="qa-option-content">
            <span class="qa-option-text">{{ t('qaCustomOption') }}</span>
          </span>
        </label>
      </div>
      <input
        v-if="currentAnswer?.selectedOption === -1"
        ref="customInputRef"
        type="text"
        class="qa-custom-input"
        :placeholder="t('qaCustomPlaceholder')"
        :value="currentAnswer?.customAnswer"
        @input="updateCustomInput(currentIndex, ($event.target as HTMLInputElement).value)"
        @keydown.enter="onCustomInputEnter"
      />
    </div>

    <div v-else class="qa-confirm-list">
      <div v-for="(q, qi) in questions" :key="q.id" class="qa-confirm-pair">
        <div class="qa-confirm-question">
          <span v-if="hasMultiple">{{ qi + 1 }}. </span>{{ q.question }}
        </div>
        <div class="qa-confirm-answer">{{ getDisplayAnswer(qi) }}</div>
      </div>
    </div>

    <div class="qa-footer">
      <div class="qa-footer-left">
        <button v-if="step === 'questions'" type="button" class="qa-ghost-btn" @click="handleCancel">
          <span class="control-label">{{ t('qaCancel') }}</span>
        </button>
        <button v-else type="button" class="qa-ghost-btn" @click="goBack">
          <span class="control-label">{{ t('qaBack') }}</span>
        </button>
      </div>
      <div class="qa-footer-right">
        <template v-if="step === 'questions'">
          <button
            v-if="hasMultiple && currentIndex > 0"
            type="button"
            class="approval-btn qa-nav-btn"
            @click="goToQuestion(currentIndex - 1)"
          >
            <ChevronLeft :size="13" aria-hidden="true" />
            <span class="control-label">{{ t('qaPrevQuestion') }}</span>
          </button>
          <button
            v-if="!isLastQuestion"
            type="button"
            class="approval-btn"
            :class="allAnswered ? 'qa-nav-btn' : 'approval-btn--approve'"
            :disabled="!currentAnswered"
            @click="goNext"
          >
            <span class="control-label">{{ t('qaNextQuestion') }}</span>
            <ChevronRight :size="13" aria-hidden="true" />
          </button>
          <button
            v-if="allAnswered || isLastQuestion"
            type="button"
            class="approval-btn approval-btn--approve"
            :disabled="!allAnswered"
            @click="goToConfirm"
          >
            <span class="control-label">{{ allAnswered ? t('qaSubmit') : t('qaNext') }}</span>
          </button>
        </template>
        <button
          v-else
          type="button"
          class="approval-btn approval-btn--approve"
          @click="handleSubmit"
        >
          <span class="control-label">{{ t('qaConfirm') }}</span>
        </button>
      </div>
    </div>
  </aside>
</template>

<style scoped src="./toolDock.css"></style>
<style scoped>
.qa-dock {
  gap: 12px;
  padding: 14px 16px;
  border-radius: 12px;
}

.qa-header {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}

.qa-progress-text {
  color: var(--text-secondary);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.qa-dots {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  margin-inline-start: auto;
}

.qa-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  border: 0;
  padding: 0;
  background: var(--border-strong, var(--border-default));
  opacity: 0.55;
  cursor: pointer;
  transition: width 160ms ease, background-color 160ms ease, opacity 160ms ease;
}

.qa-dot:hover {
  opacity: 0.85;
}

.qa-dot--answered {
  background: var(--sb-brand);
  opacity: 0.45;
}

.qa-dot--active {
  width: 18px;
  background: var(--sb-brand);
  opacity: 1;
}

.qa-pager {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
  padding: 2px 3px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
}

.qa-pager-count {
  display: inline-flex;
  align-items: center;
  height: 20px;
  padding: 0 4px;
  color: var(--text-secondary);
  font-family: var(--font-mono);
  font-size: 11px;
  line-height: 1;
  font-variant-numeric: tabular-nums;
}

.qa-pager-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  padding: 0;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--text-secondary);
  line-height: 0;
  cursor: pointer;
}

.qa-pager-btn svg {
  display: block;
}

.qa-pager-btn:hover:not(:disabled) {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.qa-pager-btn:disabled {
  opacity: 0.35;
  cursor: default;
}

.qa-stage {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
  overflow-wrap: anywhere;
}

.qa-question-title {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  color: var(--text-primary);
  line-height: 1.45;
}

.qa-question-index {
  color: var(--text-secondary);
  margin-right: 4px;
}

.qa-options {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.qa-option {
  position: relative;
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 9px 12px;
  border-radius: 9px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
  cursor: pointer;
  transition: background-color 140ms ease, border-color 140ms ease;
}

.qa-option:hover {
  border-color: var(--border-strong, var(--border-default));
  background: var(--bg-hover);
}

.qa-option--selected,
.qa-option--selected:hover {
  border-color: var(--primary-alpha-30, var(--sb-brand));
  background: var(--primary-alpha-08);
}

.qa-option input[type='radio'] {
  position: absolute;
  top: 50%;
  left: 16px;
  opacity: 0;
  width: 1px;
  height: 1px;
  margin: 0;
  pointer-events: none;
}

.qa-option:has(input:focus-visible) {
  outline: 2px solid var(--focus-ring, var(--sb-brand));
  outline-offset: 1px;
}

.qa-option-radio {
  width: 16px;
  height: 16px;
  margin-top: 2px;
  border-radius: 50%;
  border: 1.5px solid var(--border-strong, var(--border-default));
  flex-shrink: 0;
  position: relative;
  transition: border-color 140ms ease, background-color 140ms ease;
}

.qa-option--selected .qa-option-radio {
  border-color: var(--sb-brand);
  background: var(--sb-brand);
}

.qa-option--selected .qa-option-radio::after {
  content: '';
  position: absolute;
  inset: 4px;
  border-radius: 50%;
  background: #ffffff;
}

.qa-option-content {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  flex: 1;
}

.qa-option-text {
  font-size: 13px;
  font-weight: 500;
  line-height: 1.4;
  color: var(--text-primary);
}

.qa-option-desc {
  font-size: 12px;
  line-height: 1.4;
  color: var(--text-secondary);
}

.qa-custom-input {
  width: 100%;
  border: 1px solid var(--primary-alpha-30, var(--border-default));
  border-radius: 8px;
  padding: 8px 11px;
  background: var(--input-bg, var(--bg-main));
  color: var(--text-primary);
  font-size: 13px;
  outline: none;
  font-family: inherit;
  transition: border-color 140ms ease, box-shadow 140ms ease;
}

.qa-custom-input:focus {
  border-color: var(--sb-brand);
  box-shadow: 0 0 0 2px var(--primary-alpha-12, transparent);
}

.qa-confirm-list {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--border-subtle);
  border-radius: 9px;
  background: var(--bg-subtle);
  overflow: hidden;
  overflow-wrap: anywhere;
}

.qa-confirm-pair {
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 10px 12px;
}

.qa-confirm-pair + .qa-confirm-pair {
  border-top: 1px solid var(--border-subtle);
}

.qa-confirm-question {
  font-size: 12px;
  color: var(--text-secondary);
  line-height: 1.4;
}

.qa-confirm-answer {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  line-height: 1.4;
}

.qa-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-top: 10px;
  border-top: 1px solid var(--border-subtle);
}

.qa-footer-left,
.qa-footer-right {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.qa-ghost-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 28px;
  padding: 0 10px;
  border: 1px solid transparent;
  border-radius: 7px;
  background: transparent;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  line-height: 1;
  cursor: pointer;
  transition: background-color 130ms ease, color 130ms ease;
}

.qa-ghost-btn:hover {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.approval-btn {
  gap: 3px;
  min-height: 28px;
  padding: 0 11px;
  line-height: 1;
}

.approval-btn svg {
  display: block;
  flex-shrink: 0;
}

.qa-nav-btn {
  background: var(--input-bg);
  border: 1px solid var(--border-default, var(--border-subtle));
  color: var(--text-secondary);
}

.qa-nav-btn:hover:not(:disabled) {
  color: var(--text-primary);
  border-color: var(--border-strong, var(--border-default));
  background: var(--bg-hover);
}

.approval-btn:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}
</style>
