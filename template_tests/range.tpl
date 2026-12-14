{% for i in range(3) %}{{ i }}{% endfor %}
{{ range(2, 5)|join:"," }}
{{ range(10, 0, -3)|join:"," }}
{{ range(0, 10, 4)|join:"," }}
{{ range(5, 2)|length }}
{{ range(-2)|length }}
{{ range(simple.number, simple.number + 2)|join:"," }}
{% for i in range(1, 4) %}{{ forloop.Counter }}:{{ i }} {% endfor %}
{% with range="shadowed" %}{{ range }}{% endwith %}
