import type { CanceledTask, CommitAuthor, ConfirmedTask, NewTaskMessage, TaskAnswer, TaskDetail, Tasks } from './types.gen'
import { request } from './client'

export function getTasks(before?: number): Promise<Tasks> {
  return request('GET', `tasks${before === undefined ? '' : `?before=${before}`}`)
}

export function getTask(id: number): Promise<TaskDetail> {
  return request('GET', `tasks/${id}`)
}

export function confirmTask(id: number): Promise<ConfirmedTask> {
  return request('POST', `tasks/${id}/confirm`)
}

export function cancelTask(id: number): Promise<CanceledTask> {
  return request('POST', `tasks/${id}/cancel`)
}

// key 是这一次提交的编号，重发同一次提交时要用同一个，主程序据此不把同一句话带两次。
export function sendTaskMessage(id: number, text: string, urgent: boolean, key: string): Promise<void> {
  return request('POST', `tasks/${id}/messages`, { body: { text, urgent, key } satisfies NewTaskMessage })
}

export function answerTaskQuestion(id: number, question: number, text: string): Promise<void> {
  return request('POST', `tasks/${id}/questions/${question}/answer`, { body: { text } satisfies TaskAnswer })
}

export function getCommitAuthor(): Promise<CommitAuthor> {
  return request('GET', 'commit-author')
}

export function setCommitAuthor(author: CommitAuthor): Promise<void> {
  return request('PUT', 'commit-author', { body: author })
}
