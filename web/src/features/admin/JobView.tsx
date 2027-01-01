import { Disclosure, ErrorState, errorText, Skeleton, StepList, SuccessCheck, type StepItem } from '@devxpro/mcp-gatekeeper-ui'
import { TriangleAlert } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useJob } from '@/lib/queries'
import { stepStates } from '@/lib/status'
import type { Job } from '@/lib/types'

// A deployer job (deployapi.Job): its steps as a StepList, the build and check log under "Build log", and the outcome.
// useJob polls it every second until it ends. What the page behind shows of it is read before the outcome is said.

/** stepWord is the human word of a deployer step; unknown names are shown as they are. */
function useStepWord() {
  const { t } = useTranslation()
  return (name: string) => t(`job.step.${name}`, { defaultValue: name.charAt(0).toUpperCase() + name.slice(1).replace(/[_-]/g, ' ') })
}

export function JobView({ jobId, doneText, onEnd }: { jobId: string; doneText: string; onEnd?: (job: Job) => unknown }) {
  const { t } = useTranslation()
  const job = useJob(jobId)
  const word = useStepWord()
  const ended = useRef(false)
  const [told, setTold] = useState(false)
  const j = job.data

  useEffect(() => {
    if (!j || ended.current || (j.state !== 'succeeded' && j.state !== 'failed')) return
    ended.current = true
    void Promise.resolve(onEnd?.(j)).finally(() => setTold(true))
  }, [j, onEnd])

  if (job.error && !j) return <ErrorState compact text={errorText(job.error, t)} onRetry={() => void job.refetch()} />
  if (!j) {
    return (
      <div aria-busy="true" className="flex flex-col gap-4 py-2">
        {[0, 1, 2, 3].map((i) => (
          <Skeleton key={i} className="h-5 w-2/3" />
        ))}
      </div>
    )
  }

  // After a failure the deployer leaves the remaining steps queued: they were never run, and say so.
  const steps: StepItem[] = stepStates(j).map(({ step, state }, i) => ({
    key: `${i}-${step.name}`,
    label: word(step.name),
    state,
    detail:
      j.state === 'failed' && state === 'pending' ? (
        <span className="type-footnote text-label-3">{t('job.not_run')}</span>
      ) : step.detail && state !== 'pending' ? (
        <span className="type-footnote text-label-2">{step.detail}</span>
      ) : undefined,
  }))
  const failedStep = stepStates(j).find((s) => s.state === 'failed')

  return (
    <div className="flex flex-col">
      {told && j.state === 'succeeded' && (
        <div className="flex flex-col items-center pt-2 pb-6 text-center">
          <SuccessCheck />
          <p className="mt-4 type-title-3" role="status">
            {doneText}
          </p>
        </div>
      )}
      {j.state === 'queued' && <p className="mb-4 type-subheadline text-label-2">{t('job.queued')}</p>}
      {steps.length > 0 ? <StepList steps={steps} /> : j.state !== 'succeeded' && <p className="type-subheadline text-label-2">{t('job.waiting')}</p>}
      {told && j.state === 'failed' && (
        <div role="alert" className="mt-6 flex gap-3 rounded-lg bg-fill p-4">
          <TriangleAlert aria-hidden className="size-6 shrink-0 text-warning" />
          <p className="type-body">
            {failedStep ? t('job.failed.step', { step: word(failedStep.step.name) }) : t('job.failed')}
            {failedStep?.step.detail ? ` ${failedStep.step.detail}` : ''}
          </p>
        </div>
      )}
      {j.log_tail && (
        <div className="mt-5">
          <Disclosure label={t('job.log')} defaultOpen={j.state === 'failed'}>
            <pre dir="ltr" className="max-h-64 overflow-auto rounded-md bg-fill p-3 font-mono text-[12px] leading-4 break-words whitespace-pre-wrap text-label-2">
              {j.log_tail}
            </pre>
          </Disclosure>
        </div>
      )}
    </div>
  )
}
