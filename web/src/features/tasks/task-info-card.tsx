import type { Ref } from 'react'
import type { TaskDetail, TaskFile } from '@/core/api'
import { formatUSD } from '@/shared/money'
import { formatDateTime, formatRelative } from '@/shared/time'
import { Card, CopyButton, DescriptionList, ExternalLink, TextLink } from '@/shared/ui'
import { diffStatText, durationText, targetLabel } from './labels'
import { taskPath } from './paths'

function baseLabel(target: string): string {
  return target.startsWith('https://') ? '远端默认分支' : 'master，不存在时为 main'
}

export function TaskInfoCard({ ref, data, now }: { ref: Ref<HTMLElement>, data: TaskDetail, now: number }) {
  const { task } = data
  return (
    <Card ref={ref} tabIndex={-1} aria-label="任务属性">
      <DescriptionList
        items={[
          data.website_url !== '' && { label: '网页', value: <ExternalLink href={data.website_url}>{data.website_url}</ExternalLink> },
          data.files.length > 0 && { label: '文件', value: <Files files={data.files} /> },
          data.links_expire_at !== undefined && { label: '链接有效期至', value: formatDateTime(data.links_expire_at) },
          { label: '仓库', value: targetLabel(task.target) },
          data.based_on !== 0 && { label: '接续任务', value: <TextLink to={taskPath(data.based_on)}>{`#${data.based_on}`}</TextLink> },
          data.based_on === 0 && task.target !== '' && { label: '基准分支', value: baseLabel(task.target) },
          { label: '创建时间', value: formatDateTime(task.created_at) },
          data.confirmed_at !== undefined && { label: '确认时间', value: formatDateTime(data.confirmed_at) },
          task.started_at !== undefined && { label: '开始时间', value: formatDateTime(task.started_at) },
          task.finished_at !== undefined && { label: '结束时间', value: formatDateTime(task.finished_at) },
          task.started_at !== undefined && { label: '耗时', value: durationText(data.elapsed_seconds) },
          task.cost_micro_usd > 0 && { label: '费用', value: formatUSD(task.cost_micro_usd) },
          task.started_at !== undefined && { label: '轮数', value: data.turns },
          data.progress_at !== undefined && { label: '最近进度', value: task.finished_at === undefined ? formatRelative(data.progress_at, new Date(now)) : formatDateTime(data.progress_at) },
          data.branch !== '' && { label: '结果分支', value: <Branch name={data.branch} /> },
          data.has_patch && { label: '未提交的改动', value: '已保存为补丁' },
          data.diff_stat !== undefined && { label: '改动统计', value: diffStatText(data.diff_stat) },
        ]}
      />
      {data.commits.length > 0 && (
        <div className="space-y-1 border-t border-gray-400 pt-4">
          <h3 className="text-13 text-gray-900">提交</h3>
          <ul className="space-y-1">
            {data.commits.map((title, index) => (
              // eslint-disable-next-line react/no-array-index-key -- 接口只给提交的标题，标题可能重复
              <li key={index} className="break-words">{title}</li>
            ))}
          </ul>
        </div>
      )}
    </Card>
  )
}

function Files({ files }: { files: TaskFile[] }) {
  return (
    <ul className="space-y-1">
      {files.map(file => <li key={file.name}><ExternalLink href={file.url}>{file.name}</ExternalLink></li>)}
    </ul>
  )
}

function Branch({ name }: { name: string }) {
  return (
    <span className="flex items-center gap-1">
      <span className="min-w-0 font-mono text-13 break-all">{name}</span>
      <span className="-my-3 shrink-0 sm:-my-1.5"><CopyButton text={name} label="复制分支名" /></span>
    </span>
  )
}
