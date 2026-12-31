'use strict';

// “提个bug”：资产库和审片共用的内容，窗口各用各的。写好以后由程序发到 Lark 群，见 bug.go。

const BUG_MAX = 1000;
const bugBody = () => `<textarea id="bug-text" name="text" rows="6" maxlength="${BUG_MAX}" placeholder="在哪一页、点了什么、出了什么问题" aria-label="遇到的问题"></textarea>
  <p class="su-hint">会发到 Lark 群，带上你的用户名、发送时间、程序版本和电脑系统。只能发文字，不能带截图。</p>`;

// sendBug 返回要告诉用户的话。page 是在哪边写的：assets 资产库，review 审片
async function sendBug(text, page) {
  if (!text.trim()) throw new Error('请写下遇到的问题');
  const r = await post('/api/bug', { text, page });
  return r.sent ? '已发到 Lark 群' : `已经记下，之后会自动发送：${r.why}`;
}
