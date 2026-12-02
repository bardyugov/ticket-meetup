package main

import (
	"html/template"
	"net/http"

	"github.com/gin-gonic/gin"
)

var page = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="ru"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Билет на встречу</title>
<body><main>
{{if eq .Mode "controller"}}
<h1>Проверка билета</h1>
<form>
<label>Токен контролёра <input id="token" type="password" required></label><br>
<label>Номер встречи <input id="meeting" required></label><br>
<label>QR-код <input id="code" required autocomplete="off"></label><br>
<button>Проверить билет</button>
</form>
{{else}}
<h1>Посещаемость встречи</h1>
<form>
<label>Токен организатора <input id="token" type="password" required></label>
<button>Показать сводку</button>
<button value="csv">Выгрузить CSV</button>
</form>
{{end}}
<p id="result" role="status"></p>
</main><script>
const mode = {{.Mode}}, meeting = {{.Meeting}};
const field = id => document.getElementById(id);
const labels = {allowed: 'Проход разрешён', already_used: 'Уже использован', wrong_meeting: 'Другая встреча', expired: 'Срок билета истёк', invalid: 'Недействительный билет'};
document.querySelector('form').addEventListener('submit', async event => {
  event.preventDefault();
  const headers = {Authorization: 'Bearer ' + field('token').value};
  const output = field('result');
  output.textContent = 'Проверяем…';
  try {
    if (mode === 'controller') {
      const response = await fetch('/scan', {method: 'POST', headers: {...headers, 'Content-Type': 'application/json'}, body: JSON.stringify({meeting_id: field('meeting').value, code: field('code').value})});
      if (!response.ok) throw new Error(response.status);
      output.textContent = labels[(await response.json()).result];
      field('code').value = '';
      field('code').focus();
    } else {
      const csv = event.submitter?.value === 'csv';
      const response = await fetch('/events/' + encodeURIComponent(meeting) + '/report' + (csv ? '.csv' : ''), {headers});
      if (!response.ok) throw new Error(response.status);
      if (csv) {
        const link = document.createElement('a');
        link.href = URL.createObjectURL(await response.blob());
        link.download = 'attendance.csv';
        link.click();
        setTimeout(() => URL.revokeObjectURL(link.href), 1000);
        output.textContent = 'CSV сформирован';
      } else {
        const report = await response.json();
        output.textContent = report.name + '. Выдано: ' + report.issued + '. Вошло: ' + report.entered + '. Осталось: ' + report.unused;
      }
    }
  } catch (error) {
    output.textContent = 'Ошибка запроса (' + error.message + ')';
  }
});
</script></body></html>`))

func renderPage(c *gin.Context, mode, meeting string) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Status(http.StatusOK)
	if err := page.Execute(c.Writer, struct{ Mode, Meeting string }{mode, meeting}); err != nil {
		c.Error(err)
	}
}
