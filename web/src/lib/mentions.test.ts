import { describe, expect, it } from 'vitest'
import { activeToken, complete, matches, mentionName, mentionedRepos } from './mentions'

describe('activeToken', () => {
  it('finds @ after a space or at the start, and / only at the start', () => {
    expect(activeToken('look at @k3s', 12)).toEqual({ trigger: '@', query: 'k3s', start: 8 })
    expect(activeToken('@', 1)).toEqual({ trigger: '@', query: '', start: 0 })
    expect(activeToken('/dep', 4)).toEqual({ trigger: '/', query: 'dep', start: 0 })
    expect(activeToken('  /dep', 6)).toEqual({ trigger: '/', query: 'dep', start: 2 })
    expect(activeToken('run /dep', 8)).toBeNull()
    expect(activeToken('me@example.com', 14)).toBeNull()
    expect(activeToken('@app then', 9)).toBeNull()
    expect(activeToken('@octo/ap', 8)).toEqual({ trigger: '@', query: 'octo/ap', start: 0 })
  })
})

describe('complete', () => {
  it('replaces the token and puts the caret after it', () => {
    const text = 'look at @k3 please'
    const done = complete(text, 11, { trigger: '@', query: 'k3', start: 8 }, 'k3s-cluster')
    expect(done).toEqual({ text: 'look at @k3s-cluster please', caret: 21 })
    expect(complete('/de', 3, { trigger: '/', query: 'de', start: 0 }, 'app-deploy')).toEqual({
      text: '/app-deploy ',
      caret: 12,
    })
  })
})

describe('repos', () => {
  const repos = ['octo/app', 'octo/infra', 'other/app']
  it('names a repo by name unless another has it', () => {
    expect(mentionName('octo/infra', repos)).toBe('infra')
    expect(mentionName('octo/app', repos)).toBe('octo/app')
  })
  it('finds the repos a message names, once each', () => {
    expect(mentionedRepos('@infra and @octo/app, @Infra.', repos)).toEqual([
      'octo/infra',
      'octo/app',
    ])
    expect(mentionedRepos('@app is ambiguous; mail me@infra.dev', repos)).toEqual([])
  })
})

describe('matches', () => {
  it('puts prefixes first and caps the list', () => {
    const opts = ['k3s-cluster', 'alert-agent', 'agent-hub', 'cluster-tools']
    expect(matches(opts, 'clu', (o) => o)).toEqual(['cluster-tools', 'k3s-cluster'])
    expect(matches(opts, '', (o) => o, 2)).toEqual(['agent-hub', 'alert-agent'])
  })
})
