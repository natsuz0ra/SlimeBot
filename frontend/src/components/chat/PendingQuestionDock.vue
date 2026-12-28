<script setup lang="ts">
import { ref, useId } from 'vue'
import { CircleHelp } from 'lucide-vue-next'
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
const groupId = useId()
const answers = ref<Answer[]>(props.questions.map(q => ({
  questionId: q.id, selectedOption: -2, customAnswer: '',
})))

function selectOption(qIndex: number, optionIndex: number) {
  const prev = answers.value[qIndex]
  if (!prev) return
  answers.value[qIndex] = { questionId: prev.questionId, selectedOption: optionIndex, customAnswer: '' }
}

function selectCustom(qIndex: number) {
  const prev = answers.value[qIndex]
  if (!prev) return
  answers.value[qIndex] = { questionId: prev.questionId, selectedOption: -1, customAnswer: '' }
}

function updateCustomInput(qIndex: number, value: string) {
  const prev = answers.value[qIndex]
  if (!prev) return
  answers.value[qIndex] = { questionId: prev.questionId, selectedOption: prev.selectedOption, customAnswer: value }
}

function allAnswered(): boolean {
  return answers.value.every((a) => {
    if (!a) return false
    if (a.selectedOption >= 0) return true
    return a.customAnswer.trim().length > 0
  })
}

function getDisplayAnswer(qIndex: number): string {
  const a = answers.value[qIndex]
  if (!a) return ''
  if (a.selectedOption >= 0) return props.questions[qIndex]?.options[a.selectedOption] ?? ''
  return a.customAnswer.trim()
}

function goToConfirm() {
  if (!allAnswered()) return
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
    <div class="approval-row">
      <span class="approval-chip"><CircleHelp :size="13" aria-hidden="true" />{{ t('qaTitle') }}</span>
      <span class="qa-step-label">{{ t(step === 'questions' ? 'qaStepQuestions' : 'qaStepConfirm') }}</span>
      <div class="approval-actions">
        <template v-if="step === 'questions'">
          <button type="button" class="approval-btn approval-btn--reject" @click="handleCancel">
            {{ t('qaCancel') }}
          </button>
          <button
            type="button"
            class="approval-btn approval-btn--approve"
            :disabled="!allAnswered()"
            @click="goToConfirm"
          >
            {{ t('qaNext') }}
          </button>
        </template>
        <template v-else>
          <button type="button" class="approval-btn approval-btn--reject" @click="goBack">
            {{ t('qaBack') }}
          </button>
          <button
            type="button"
            class="approval-btn approval-btn--approve"
            @click="handleSubmit"
          >
            {{ t('qaSubmit') }}
          </button>
        </template>
      </div>
    </div>
    <div :key="step" class="qa-body sb-scrollbar">
      <!-- Questions step -->
      <template v-if="step === 'questions'">
        <div v-for="(q, qi) in questions" :key="q.id" class="qa-question-block">
          <div class="qa-question-text">
            <span class="qa-question-index">{{ qi + 1 }}.</span>
            {{ q.question }}
          </div>
          <div class="qa-options">
            <label
              v-for="(opt, oi) in q.options"
              :key="oi"
              class="qa-option"
              :class="{ 'qa-option--selected': answers[qi]?.selectedOption === oi }"
            >
              <input
                type="radio"
                :name="groupId + '-' + qi"
                :checked="answers[qi]?.selectedOption === oi"
                @change="selectOption(qi, oi)"
              />
              <span class="qa-option-radio" />
              <span class="qa-option-text">{{ opt }}</span>
              <span
                v-if="q.option_descriptions?.[oi]"
                class="qa-option-help ml-auto flex-shrink-0"
                tabindex="0"
                :aria-label="q.option_descriptions[oi]"
                v-tooltip.instant="q.option_descriptions[oi]"
              >
                <span class="qa-option-help-icon">?</span>
              </span>
            </label>
            <!-- Custom input option -->
            <label
              class="qa-option"
              :class="{ 'qa-option--selected': answers[qi]?.selectedOption === -1 }"
            >
              <input
                type="radio"
                :name="groupId + '-' + qi"
                :checked="answers[qi]?.selectedOption === -1"
                @change="selectCustom(qi)"
              />
              <span class="qa-option-radio" />
              <span class="qa-option-text">{{ t('qaCustomOption') }}</span>
            </label>
          </div>
          <input
            v-if="answers[qi]?.selectedOption === -1"
            type="text"
            class="qa-custom-input"
            :placeholder="t('qaCustomPlaceholder')"
            :value="answers[qi]?.customAnswer"
            @input="updateCustomInput(qi, ($event.target as HTMLInputElement).value)"
          />
        </div>
      </template>

      <!-- Confirm step -->
      <template v-else>
        <div class="qa-confirm-title">{{ t('qaConfirmTitle') }}</div>
        <div v-for="(q, qi) in questions" :key="q.id" class="qa-confirm-pair">
          <div class="qa-confirm-question">{{ q.question }}</div>
          <div class="qa-confirm-answer">{{ getDisplayAnswer(qi) }}</div>
        </div>
      </template>
    </div>
  </aside>
</template>

<style scoped src="./toolDock.css"></style>
<style scoped>
.qa-step-label {
  color: var(--text-secondary);
  font-size: 12px;
}

.qa-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
  max-height: 40dvh;
  overflow: auto;
  overflow-wrap: anywhere;
  padding: 8px;
  border: 1px solid var(--tool-section-border);
  border-radius: 8px;
  background: var(--bg-subtle);
}
.approval-btn:disabled { cursor: not-allowed; opacity: 0.5; }

.qa-question-block {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.qa-question-text {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  line-height: 1.5;
}

.qa-question-index {
  color: var(--text-secondary);
  margin-right: 4px;
}

.qa-options {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding-left: 8px;
}

.qa-option {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  border-radius: 8px;
  cursor: pointer;
  transition: background-color 150ms ease;
}

.qa-option:hover {
  background: var(--bg-hover, var(--tool-section-bg));
}

.qa-option--selected,
.qa-option--selected:hover {
  background: var(--primary-alpha-06);
}

.qa-option input[type='radio'] {
  position: absolute;
  opacity: 0;
  width: 1px;
  height: 1px;
}

.qa-option:has(input:focus-visible) {
  outline: 2px solid var(--focus-ring);
}

.qa-option-radio {
  width: 16px;
  height: 16px;
  border-radius: 50%;
  border: 2px solid var(--border-strong, var(--border-default));
  flex-shrink: 0;
  position: relative;
  transition: border-color 150ms ease;
}

.qa-option--selected .qa-option-radio {
  border-color: var(--tool-running-dot);
}

.qa-option--selected .qa-option-radio::after {
  content: '';
  position: absolute;
  inset: 2px;
  border-radius: 50%;
  background: var(--tool-running-dot);
}

.qa-option-text {
  font-size: 13px;
  color: var(--text-primary);
}

.qa-option-help {
  display: inline-flex;
  align-items: center;
  cursor: help;
}

.qa-option-help-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  font-size: 10px;
  font-weight: 700;
  background: var(--tool-section-border);
  color: var(--text-secondary);
  line-height: 1;
  cursor: help;
}

.qa-custom-input {
  margin-left: 8px;
  width: calc(100% - 8px);
  border: 1px solid var(--tool-section-border);
  border-radius: 8px;
  padding: 8px 10px;
  background: var(--tool-section-bg);
  color: var(--text-primary);
  font-size: 13px;
  outline: none;
  font-family: inherit;
}

.qa-custom-input:focus {
  border-color: var(--sb-brand);
}

.qa-confirm-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-secondary);
  margin-bottom: 4px;
}

.qa-confirm-pair {
  border: 1px solid var(--tool-section-border);
  border-radius: 10px;
  padding: 10px;
  background: var(--tool-section-bg);
}

.qa-confirm-question {
  font-size: 13px;
  color: var(--text-secondary);
  margin-bottom: 4px;
}

.qa-confirm-answer {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
}
</style>
