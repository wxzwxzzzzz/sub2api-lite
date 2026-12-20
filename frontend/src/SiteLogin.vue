<script setup lang="ts">
import { computed, shallowRef } from 'vue'
import { consoleBase } from './api/url'
import { enterConsole, loginPath, submitLogin } from './siteOwner'

const username = shallowRef('')
const password = shallowRef('')
const flow = shallowRef('')
const code = shallowRef('')
const error = shallowRef('')
const pending = shallowRef(false)
const reveal = shallowRef(false)
const submitLabel = computed(() => {
  if (pending.value) return '正在核验…'
  return flow.value ? '验证并进入' : '登录管理后台'
})

function back() {
  flow.value = ''
  code.value = ''
  error.value = ''
}

async function login() {
  if (pending.value) return
  pending.value = true
  error.value = ''
  try {
    const data = flow.value
      ? await submitLogin('/api/user/login/2fa', {
          code: code.value.trim(),
          flow_token: flow.value,
          method: '2fa'
        })
      : await submitLogin('/api/user/login', { username: username.value.trim(), password: password.value })
    password.value = ''
    if (data.require_verification) {
      if (!data.flow_token || !data.methods?.some((m) => m.method === '2fa' && m.available)) {
        throw new Error('请到主站完成二次验证，再使用站长账号登录。')
      }
      flow.value = data.flow_token
      return
    }
    await enterConsole(data)
    if (location.pathname === loginPath) {
      location.replace(`${consoleBase}admin/accounts`)
    } else {
      location.reload()
    }
  } catch (e) {
    error.value = e instanceof Error && /[\u4e00-\u9fff]/.test(e.message) ? e.message : '连接失败，请稍后重试。'
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <main class="access-wrap">
    <form class="access-panel" method="post" :action="loginPath" @submit.prevent="login">
      <div class="signature"><img src="/logo.svg" width="30" height="30" alt="" />Sub2API Lite</div>
      <h1>{{ flow ? '两步验证' : '号池管理' }}</h1>
      <p class="caption">{{ flow ? '输入身份验证器生成的验证码。' : '使用 GutsAi 的 New API 站长账号登录。' }}</p>
      <template v-if="!flow">
        <label for="owner-account">账号或邮箱</label>
        <input
          id="owner-account"
          v-model="username"
          autocomplete="username"
          required
          autocapitalize="none"
          spellcheck="false"
          maxlength="254"
        />
        <label for="owner-password">密码</label>
        <div class="secret-field">
          <input
            id="owner-password"
            v-model="password"
            :type="reveal ? 'text' : 'password'"
            autocomplete="current-password"
            required
          />
          <button type="button" :aria-pressed="reveal" @click="reveal = !reveal">
            {{ reveal ? '隐藏' : '显示' }}
          </button>
        </div>
      </template>
      <template v-else>
        <label for="owner-otp">验证码</label>
        <input id="owner-otp" v-model="code" required autocomplete="one-time-code" maxlength="32" />
      </template>
      <p v-if="error" class="err" role="alert">{{ error }}</p>
      <button class="enter" type="submit" :disabled="pending">{{ submitLabel }}</button>
      <button v-if="flow" type="button" class="go-back" :disabled="pending" @click="back">重新登录</button>
      <a v-else href="/">返回 GutsAi</a>
    </form>
  </main>
</template>
<style scoped>
.access-wrap {
  min-height: 100vh;
  min-height: 100dvh;
  display: grid;
  place-items: center;
  background: #f4f6fa;
  color: #19243c;
  padding: 24px 16px;
  font-family: Inter, 'PingFang SC', 'Microsoft YaHei', sans-serif;
}
.access-panel {
  width: min(416px, 100%);
  padding: 38px 36px 30px;
  background: #fff;
  border: 1px solid #dfe5ec;
  border-radius: 20px;
  box-shadow: 0 12px 36px #1b31500b;
}
.signature {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 17px;
  font-weight: 650;
  letter-spacing: -0.025em;
}
.access-panel h1 {
  font-size: 28px;
  line-height: 1.32;
  letter-spacing: -0.025em;
  font-weight: 680;
  margin: 34px 0 7px;
}
.caption {
  font-size: 14px;
  line-height: 1.6;
  color: #596680;
  margin-bottom: 28px;
}
.access-panel label {
  display: block;
  margin: 18px 0 7px;
  font-size: 14px;
  font-weight: 550;
}
.access-panel input {
  width: 100%;
  height: 46px;
  padding: 0 13px;
  outline: none;
  border: 1px solid #cbd4e2;
  color: #17223b;
  background: white;
  border-radius: 9px;
  font-size: 16px;
}
.access-panel input:focus {
  border-color: #4457d8;
  box-shadow: 0 0 0 3px #4355dd19;
}
.secret-field {
  position: relative;
}
.secret-field input {
  padding-right: 62px;
}
.secret-field button {
  position: absolute;
  right: 0;
  top: 0;
  padding: 0 14px;
  height: 100%;
  font-size: 13px;
  color: #4252b7;
}
.enter {
  margin: 26px 0 0;
  width: 100%;
  height: 47px;
  background: #3648be;
  color: white;
  border-radius: 9px;
  font-weight: 600;
  font-size: 15px;
}
.enter:hover {
  background: #263ba8;
}
.enter:disabled {
  opacity: 0.65;
  cursor: wait;
}
.access-panel a,
.go-back {
  display: block;
  color: #52607c;
  text-align: center;
  margin: 19px auto 0;
  font-size: 13px;
}
.access-panel a:hover,
.go-back:hover {
  text-decoration: underline;
}
.err {
  margin: 16px 0 0;
  font-size: 14px;
  line-height: 1.5;
  color: #ad2435;
}
@media (max-width: 460px) {
  .access-panel {
    padding: 29px 23px 25px;
  }
}
</style>
