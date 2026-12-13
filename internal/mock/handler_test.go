package mock

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func engine(t *testing.T,routes []Route,corsOrigins []string)*Engine{
	t.Helper();c:=Config{Server:ServerConfig{CORS:corsOrigins},Routes:routes};if err:=c.Validate();err!=nil{t.Fatal(err)};return New(c,nil,false)
}
func request(e *Engine,method,target,body string,headers map[string]string)*httptest.ResponseRecorder{
	r:=httptest.NewRequest(method,target,strings.NewReader(body))
	for k,v:=range headers{r.Header.Set(k,v)}
	w:=httptest.NewRecorder();e.ServeHTTP(w,r);return w
}
func TestMethods(t *testing.T){
	for _,method:=range []string{"GET","POST","PUT","PATCH","DELETE","HEAD","OPTIONS"}{t.Run(method,func(t *testing.T){e:=engine(t,[]Route{{Method:method,Path:"/",Response:Response{Body:"ok"}}},nil);w:=request(e,method,"/","",nil);if w.Code!=200{t.Fatal(w.Code)};if method=="HEAD"&&w.Body.Len()!=0{t.Fatal("HEAD body")}})}
}
func TestPathMatching(t *testing.T){
	for _,tc:=range []struct{pattern,path string;ok bool;id string}{
		{"/","/",true,""},{"/a","/a",true,""},{"/a","/b",false,""},
		{"/a","/a/",false,""},{"/a/:id","/a/42",true,"42"},
		{"/a/:id","/a/",false,""},{"/a/:id","/a/1/2",false,""},
		{"/a/:id","/b/1",false,""},{"/a/:id","/a/hello world",true,"hello world"},
		{"/a/:id","/a/hello\nworld",false,""},{"/a/:id","/a/hello\\world",false,""},
		{"/a/:id","a/1",false,""},{"/:id","/x",true,"x"},
	}{t.Run(tc.pattern+" "+tc.path,func(t *testing.T){params,ok:=matchPath(tc.pattern,tc.path);if ok!=tc.ok||ok&&params["id"]!=tc.id{t.Fatalf("%v %v",params,ok)}})}
}
func TestConditionalRouting(t *testing.T){
	routes:=[]Route{
		{Method:"POST",Path:"/payments",Match:Match{Headers:map[string]string{"X-Scenario":"test"},Query:map[string]string{"mode":"decline"},JSON:map[string]any{"amount":json.Number("10")}},Response:Response{Status:402,Body:map[string]any{"error":"declined"}}},
		{Method:"POST",Path:"/payments",Response:Response{Status:201,Body:"ok"}},
	}
	e:=engine(t,routes,nil)
	for _,tc:=range []struct{name,method,target,body,header string;status int}{
		{"all match","POST","/payments?mode=decline",`{"amount":10}`,"test",402},
		{"extra fields","POST","/payments?mode=decline",`{"amount":10,"other":true}`,"test",402},
		{"missing header","POST","/payments?mode=decline",`{"amount":10}`,"",201},
		{"wrong header","POST","/payments?mode=decline",`{"amount":10}`,"other",201},
		{"wrong query","POST","/payments?mode=ok",`{"amount":10}`,"test",201},
		{"duplicate query","POST","/payments?mode=decline&mode=decline",`{"amount":10}`,"test",201},
		{"missing query","POST","/payments",`{"amount":10}`,"test",201},
		{"wrong amount","POST","/payments?mode=decline",`{"amount":11}`,"test",201},
		{"string amount","POST","/payments?mode=decline",`{"amount":"10"}`,"test",201},
		{"null amount","POST","/payments?mode=decline",`{"amount":null}`,"test",201},
		{"invalid body","POST","/payments?mode=decline","{","test",201},
		{"trailing JSON","POST","/payments?mode=decline",`{"amount":10} {}`,"test",201},
		{"array body","POST","/payments?mode=decline","[]","test",201},
		{"null body","POST","/payments?mode=decline","null","test",201},
		{"absent field","POST","/payments?mode=decline","{}","test",201},
		{"wrong method","GET","/payments","","",405},
		{"missing path","POST","/unknown","","",404},
	}{t.Run(tc.name,func(t *testing.T){w:=request(e,tc.method,tc.target,tc.body,map[string]string{"x-scenario":tc.header});if w.Code!=tc.status{t.Fatalf("got %d want %d: %s",w.Code,tc.status,w.Body.String())}})}
}
func TestFirstMatch(t *testing.T){
	e:=engine(t,[]Route{{Method:"GET",Path:"/:id",Response:Response{Body:"first"}},{Method:"GET",Path:"/health",Response:Response{Body:"second"}}},nil)
	if w:=request(e,"GET","/health","",nil);w.Body.String()!=`"first"`{t.Fatal(w.Body.String())}
}
func TestNoMatchingConditions(t *testing.T){
	e:=engine(t,[]Route{{Method:"GET",Path:"/",Match:Match{Query:map[string]string{"x":"1"}}}},nil)
	if w:=request(e,"GET","/","",nil);w.Code!=404{t.Fatal(w.Code)}
}
func TestDuplicateHeader(t *testing.T){
	e:=engine(t,[]Route{{Method:"GET",Path:"/",Match:Match{Headers:map[string]string{"X-Test":"a"}}}},nil)
	r:=httptest.NewRequest("GET","/",nil);r.Header.Add("X-Test","a");r.Header.Add("X-Test","a")
	w:=httptest.NewRecorder();e.ServeHTTP(w,r);if w.Code!=404{t.Fatal(w.Code)}
}
func TestTemplates(t *testing.T){
	for _,tc:=range []struct{input,want string}{
		{"{{params.id}}","a\"b"},{"prefix {{params.id}} suffix","prefix a\"b suffix"},
		{"{{query.x}}","hello"},{"{{query.missing}}",""},{"{{ params.id }}","a\"b"},
		{"{{env.SECRET}}","{{env.SECRET}}"},{"{{query.recursive}}","{{params.id}}"},
		{"{{params.id}}/{{params.id}}","a\"b/a\"b"},
	}{t.Run(tc.input,func(t *testing.T){got,err:=substitute(tc.input,map[string]string{"id":"a\"b"},url.Values{"x":{"hello"},"recursive":{"{{params.id}}"}},MaxResponse);if err!=nil||got!=tc.want{t.Fatalf("%q %v",got,err)}})}
	t.Run("bounded expansion",func(t *testing.T){_,err:=substitute(strings.Repeat("{{query.x}}",1000),nil,url.Values{"x":{strings.Repeat("a",4000)}},MaxResponse);if err==nil{t.Fatal("unbounded output")}})
}
func TestResponseRendering(t *testing.T){
	c,err:=Parse([]byte(`routes:
  - method: GET
    path: /users/:id
    response:
      headers: {X-Test: mock}
      body:
        id: "{{params.id}}"
        nested: ["{{query.x}}", {value: "{{query.x}}"}]
`),false);if err!=nil{t.Fatal(err)}
	e:=New(c,nil,false);w:=request(e,"GET","/users/a%22b?x=%3Cscript%3E","",nil)
	var data map[string]any;if err:=json.Unmarshal(w.Body.Bytes(),&data);err!=nil{t.Fatal(err)}
	if data["id"]!="a\"b"||w.Header().Get("X-Test")!="mock"||!strings.HasPrefix(w.Header().Get("Content-Type"),"application/json"){t.Fatalf("%+v",data)}
}
func TestPlainText(t *testing.T){
	body:="hello {{query.name}}";e:=engine(t,[]Route{{Method:"GET",Path:"/",Response:Response{Text:&body}}},nil)
	w:=request(e,"GET","/?name=world","",nil)
	if w.Body.String()!="hello world"||!strings.HasPrefix(w.Header().Get("Content-Type"),"text/plain"){t.Fatal(w.Body.String())}
}
func TestNoBodyStatuses(t *testing.T){
	for _,status:=range []int{204,205,304}{t.Run(http.StatusText(status),func(t *testing.T){e:=engine(t,[]Route{{Method:"GET",Path:"/",Response:Response{Status:status,Body:"not sent"}}},nil);w:=request(e,"GET","/","",nil);if w.Code!=status||w.Body.Len()!=0{t.Fatal(w.Code,w.Body.String())}})}
}
func TestRequestLimits(t *testing.T){
	e:=engine(t,[]Route{{Method:"POST",Path:"/:id"},{Method:"POST",Path:"/"}},nil)
	for _,tc:=range []struct{name,target,body string;status int}{
		{"large body","/",strings.Repeat("a",MaxBody+1),413},
		{"large query","/?x="+strings.Repeat("a",8193),"",414},
		{"large path","/"+strings.Repeat("a",4097),"",414},
		{"encoded slash","/a%2Fb","",400},
		{"bad query","/?x=%ZZ","",400},
	}{t.Run(tc.name,func(t *testing.T){if w:=request(e,"POST",tc.target,tc.body,nil);w.Code!=tc.status{t.Fatal(w.Code,w.Body.String())}})}
}
func TestCORS(t *testing.T){
	for _,tc:=range []struct{name string;origins []string;origin,method,expected string;preflight bool;status int}{
		{"disabled",nil,"https://app.example","GET","",false,200},
		{"allowed",[]string{"https://app.example"},"https://app.example","GET","https://app.example",false,200},
		{"denied",[]string{"https://app.example"},"https://other.example","GET","",false,200},
		{"wildcard",[]string{"*"},"https://app.example","GET","*",false,200},
		{"preflight",[]string{"*"},"https://app.example","OPTIONS","*",true,204},
		{"denied preflight",[]string{"https://app.example"},"https://other.example","OPTIONS","",true,405},
	}{t.Run(tc.name,func(t *testing.T){e:=engine(t,[]Route{{Method:"GET",Path:"/"}},tc.origins);h:=map[string]string{"Origin":tc.origin};if tc.preflight{h["Access-Control-Request-Method"]="POST"};w:=request(e,tc.method,"/","",h);if w.Code!=tc.status||w.Header().Get("Access-Control-Allow-Origin")!=tc.expected||w.Header().Get("Access-Control-Allow-Credentials")!=""{t.Fatal(w.Code,w.Header())}})}
}
func TestDelay(t *testing.T){
	e:=engine(t,[]Route{{Method:"GET",Path:"/",Response:Response{Delay:"20ms"}}},nil)
	start:=time.Now();w:=request(e,"GET","/","",nil);if w.Code!=200||time.Since(start)<20*time.Millisecond{t.Fatal("delay missing")}
}
func TestCanceledDelay(t *testing.T){
	e:=engine(t,[]Route{{Method:"GET",Path:"/",Response:Response{Delay:"1s"}}},nil)
	ctx,cancel:=context.WithCancel(context.Background());cancel()
	r:=httptest.NewRequest("GET","/",nil).WithContext(ctx);w:=httptest.NewRecorder()
	start:=time.Now();e.ServeHTTP(w,r);if time.Since(start)>500*time.Millisecond{t.Fatal("cancellation ignored")}
}
func TestReplaceAndWatch(t *testing.T){
	c,err:=Parse([]byte(validConfig),false);if err!=nil{t.Fatal(err)}
	e:=New(c,nil,false)
	replacement,err:=Parse([]byte(strings.Replace(validConfig,"/health","/new",1)),false);if err!=nil{t.Fatal(err)}
	changed:=replacement;changed.Server.Port=9000
	if e.Replace(changed)==nil{t.Fatal("changed bind accepted")}
	if request(e,"GET","/health","",nil).Code!=200{t.Fatal("last valid config lost")}
	if err:=e.Replace(replacement);err!=nil{t.Fatal(err)}
	if request(e,"GET","/new","",nil).Code!=200||request(e,"GET","/health","",nil).Code!=404{t.Fatal("replacement not applied")}
	path:=filepath.Join(t.TempDir(),"mock.yaml")
	if err:=os.WriteFile(path,[]byte("invalid"),0600);err!=nil{t.Fatal(err)}
	ctx,cancel:=context.WithCancel(context.Background());defer cancel()
	go Watch(ctx,path,e,nil,5*time.Millisecond)
	time.Sleep(30*time.Millisecond)
	if request(e,"GET","/new","",nil).Code!=200{t.Fatal("invalid edit replaced config")}
	if err:=os.WriteFile(path,[]byte(validConfig),0600);err!=nil{t.Fatal(err)}
	deadline:=time.Now().Add(time.Second)
	for time.Now().Before(deadline){if request(e,"GET","/health","",nil).Code==200{return};time.Sleep(5*time.Millisecond)}
	t.Fatal("valid edit not loaded")
}
func TestLogPrivacy(t *testing.T){
	c:=Config{Routes:[]Route{{Method:"POST",Path:"/:id"}}};if err:=c.Validate();err!=nil{t.Fatal(err)}
	for _,jsonLog:=range []bool{false,true}{
		var out bytes.Buffer;e:=New(c,log.New(&out,"",0),jsonLog)
		request(e,"POST","/private-path?secret=private-query","private-body",map[string]string{"Authorization":"private-header"})
		if strings.Contains(out.String(),"private-"){t.Fatal("sensitive request value in logs")}
		if jsonLog{var row map[string]any;if err:=json.Unmarshal(out.Bytes(),&row);err!=nil{t.Fatal(err)};if row["status"]!=float64(200){t.Fatal(row)}}
	}
}
